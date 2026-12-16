package fxapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	expquery "umami-go/internal/analytics/experience/application/query"
	expdomain "umami-go/internal/analytics/experience/domain"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	rollupdomain "umami-go/internal/analytics/rollup/domain"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeydomain "umami-go/internal/iam/apikey/domain"
	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	secdomain "umami-go/internal/iam/security/domain"
	teamdomain "umami-go/internal/iam/team/domain"
	userdomain "umami-go/internal/iam/user/domain"
	eventdomain "umami-go/internal/ingest/event/domain"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	mcpdomain "umami-go/internal/platform/mcp/domain"
	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	webembeddomain "umami-go/internal/platform/webembed/domain"
	boarddomain "umami-go/internal/workspace/board/domain"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkdomain "umami-go/internal/workspace/link/domain"
	segmentquery "umami-go/internal/workspace/segment/application/query"
	segmentdomain "umami-go/internal/workspace/segment/domain"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/clientinfo"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
	"umami-go/shared/infrastructure/http/auth"
)

// 本文件承载全部跨座窄口形状翻译（通则 §1.8、规范 §2.4）。
// 每个适配器仅做类型映射与必要热路径缓存，不编写业务状态分支。

type userCredentialAdapter struct {
	users userdomain.Repository
}

// NewUserCredentialAdapter 将 iam.user 仓储绑定至 iam.authn 消费方声明的窄口。
func NewUserCredentialAdapter(users userdomain.Repository) authndomain.UserCredentialReader {
	return &userCredentialAdapter{users: users}
}

func (a *userCredentialAdapter) FindCredentialByUsername(ctx context.Context, username string) (authndomain.UserCredential, error) {
	u, err := a.users.FindByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return authndomain.UserCredential{}, authndomain.ErrUserNotFound
		}
		return authndomain.UserCredential{}, err
	}
	return authndomain.UserCredential{
		UserID:       u.ID,
		Username:     u.Username,
		PasswordHash: u.PasswordHash,
		Role:         u.Role,
		Disabled:     u.Disabled,
	}, nil
}

type tokenVerifierAdapter struct {
	verifier       *authncrypto.Verifier
	apiKeyVerifier *apikeyquery.VerifyAPIKey
}

// NewAuthMiddleware 将 iam.authn.Verifier（ES256 JWT）与 iam.apikey.VerifyAPIKey（umk_* 开放密钥）统一绑定至鉴权中间件。
func NewAuthMiddleware(v *authncrypto.Verifier, keyVerifier *apikeyquery.VerifyAPIKey) echo.MiddlewareFunc {
	return auth.Middleware(&tokenVerifierAdapter{
		verifier:       v,
		apiKeyVerifier: keyVerifier,
	})
}

func (a *tokenVerifierAdapter) Verify(ctx context.Context, rawToken string, now time.Time) (auth.Principal, error) {
	if strings.HasPrefix(strings.TrimSpace(rawToken), apikeydomain.KeyPrefixMarker) {
		if a.apiKeyVerifier == nil {
			return auth.Principal{}, apikeydomain.ErrKeyInvalid
		}
		verified, err := a.apiKeyVerifier.Handle(ctx, rawToken, now)
		if err != nil {
			return auth.Principal{}, err
		}
		return auth.Principal{
			ID:                verified.UserID,
			SessionNo:         "apikey:" + verified.KeyID.String(),
			ClientID:          "apikey",
			Role:              verified.Role,
			AuthKind:          "apikey",
			Scopes:            verified.Scopes,
			AllowedWebsiteIDs: verified.WebsiteIDs,
		}, nil
	}
	claims, err := a.verifier.VerifyActiveToken(ctx, rawToken, now)
	if err != nil {
		return auth.Principal{}, err
	}
	return auth.Principal{
		ID:        claims.PrincipalID,
		SessionNo: claims.SessionNo,
		ClientID:  claims.ClientID,
		Role:      claims.Role,
		AuthKind:  "jwt",
	}, nil
}

type cachedSiteEntry struct {
	exists    bool
	expiresAt time.Time
}

type websiteLookupAdapter struct {
	txMgr database.TransactionManager
	sites websitedomain.Repository
	store cache.Store
	mu    sync.RWMutex
	cache map[uuid.UUID]cachedSiteEntry
	ttl   time.Duration
}

// NewWebsiteLookupAdapter 将 workspace.website 绑定至 ingest.event 窄口（纯内存 60s 短缓存，供离线单测兼容）。
func NewWebsiteLookupAdapter(txMgr database.TransactionManager, sites websitedomain.Repository) eventdomain.WebsiteLookup {
	return NewCachedWebsiteLookupAdapter(txMgr, sites, nil)
}

// NewCachedWebsiteLookupAdapter 将 workspace.website 绑定至 ingest.event 窄口，
// 以本地短缓存 + 可选 Redis 共享缓存隔离采集热路径，避免 /api/send 每次请求同步开库事务（规范 §4.3）。
func NewCachedWebsiteLookupAdapter(txMgr database.TransactionManager, sites websitedomain.Repository, store cache.Store) eventdomain.WebsiteLookup {
	localTTL := 60 * time.Second
	if store != nil && store.Enabled() {
		// 启用共享 Redis 时缩短本地 L1 缓存至 5 秒，平衡低延迟与跨实例删除生效时效。
		localTTL = 5 * time.Second
	}
	return &websiteLookupAdapter{
		txMgr: txMgr,
		sites: sites,
		store: store,
		cache: make(map[uuid.UUID]cachedSiteEntry),
		ttl:   localTTL,
	}
}

func (a *websiteLookupAdapter) EvictLocal(websiteID uuid.UUID) {
	a.mu.Lock()
	delete(a.cache, websiteID)
	a.mu.Unlock()
}

func (a *websiteLookupAdapter) ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error) {
	now := time.Now().UTC()
	a.mu.RLock()
	if entry, ok := a.cache[websiteID]; ok && now.Before(entry.expiresAt) {
		a.mu.RUnlock()
		return entry.exists, nil
	}
	a.mu.RUnlock()

	redisKey := "site:active:" + websiteID.String()
	if a.store != nil && a.store.Enabled() {
		rCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		raw, hit, rErr := a.store.Get(rCtx, redisKey)
		cancel()
		if rErr == nil && hit {
			exists := string(raw) == "1"
			a.mu.Lock()
			a.cache[websiteID] = cachedSiteEntry{exists: exists, expiresAt: now.Add(a.ttl)}
			a.mu.Unlock()
			return exists, nil
		}
	}

	var exists bool
	err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		_, findErr := a.sites.FindByID(txCtx, websiteID)
		if errors.Is(findErr, websitedomain.ErrWebsiteNotFound) {
			exists = false
			return nil
		}
		if findErr != nil {
			return findErr
		}
		exists = true
		return nil
	})
	if err != nil {
		return false, err
	}

	if a.store != nil && a.store.Enabled() {
		val := []byte("0")
		if exists {
			val = []byte("1")
		}
		wCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = a.store.Set(wCtx, redisKey, val, 60*time.Second)
		cancel()
	}

	a.mu.Lock()
	a.cache[websiteID] = cachedSiteEntry{
		exists:    exists,
		expiresAt: now.Add(a.ttl),
	}
	a.mu.Unlock()
	return exists, nil
}

// NewCacheStore 按 REDIS_URL 初始化共享缓存；未配置时返回零开销 NoopStore，不阻断单机无 Redis 启动。
func NewCacheStore(lc fx.Lifecycle, env config.EnvConfig) (cache.Store, error) {
	if env.RedisURL == "" {
		return cache.NewNoopStore(), nil
	}
	store, err := cache.NewRedisStore(env.RedisURL, env.RedisKeyPrefix)
	if err != nil {
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	if pingErr := store.Ping(pingCtx); pingErr != nil {
		// 启动时 Redis 瞬时不可达仅记告警，运行期各组件自动按本地降级，不阻断主流程启动。
		slog.Warn("redis ping failed during startup; runtime fallback active", "error", pingErr)
	}
	cancel()
	lc.Append(fx.Hook{
		OnStop: func(context.Context) error {
			return store.Close()
		},
	})
	return store, nil
}

type localSiteEvicter interface {
	EvictLocal(websiteID uuid.UUID)
}

type websiteCacheInvalidatorAdapter struct {
	store  cache.Store
	lookup eventdomain.WebsiteLookup
}

// NewWebsiteCacheInvalidatorAdapter 在站点写事务提交后于事务外同步清理本地短缓存与 Redis 共享缓存（规范 §4.4）。
func NewWebsiteCacheInvalidatorAdapter(store cache.Store, lookup eventdomain.WebsiteLookup) websitedomain.WebsiteCacheInvalidator {
	return &websiteCacheInvalidatorAdapter{store: store, lookup: lookup}
}

func (a *websiteCacheInvalidatorAdapter) InvalidateWebsite(ctx context.Context, websiteID uuid.UUID, shareSlugs ...string) {
	if evicter, ok := a.lookup.(localSiteEvicter); ok {
		evicter.EvictLocal(websiteID)
	}
	if a.store == nil || !a.store.Enabled() {
		return
	}
	cCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_ = a.store.Delete(cCtx, "site:active:"+websiteID.String())
	seen := make(map[string]struct{}, len(shareSlugs))
	for _, slug := range shareSlugs {
		s := strings.TrimSpace(slug)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		_ = a.store.DeleteByPrefix(cCtx, "share:overview:"+s+":")
		_ = a.store.Delete(cCtx, "share:totals:"+s)
	}
}

type ingestBatchSourceAdapter struct {
	reader eventdomain.WatermarkReader
}

// NewIngestBatchSourceAdapter 将 ingest.event 水位读取契约绑定至 analytics.rollup 消费方窄口。
func NewIngestBatchSourceAdapter(reader eventdomain.WatermarkReader) rollupdomain.IngestBatchSource {
	return &ingestBatchSourceAdapter{reader: reader}
}

func (a *ingestBatchSourceAdapter) ClaimSafeWatermarks(ctx context.Context, limit int32) ([]rollupdomain.SafeBatchWatermark, error) {
	rows, err := a.reader.ClaimSafeWatermarks(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]rollupdomain.SafeBatchWatermark, 0, len(rows))
	for _, r := range rows {
		out = append(out, rollupdomain.SafeBatchWatermark{
			BatchID:      r.BatchID,
			WebsiteID:    r.WebsiteID,
			EventCount:   r.EventCount,
			MinCreatedAt: r.MinCreatedAt,
			MaxCreatedAt: r.MaxCreatedAt,
		})
	}
	return out, nil
}

func (a *ingestBatchSourceAdapter) ListEventsByBatchIDs(ctx context.Context, websiteID uuid.UUID, batchIDs []int64) ([]rollupdomain.SourceEvent, error) {
	rows, err := a.reader.ListEventsByBatchIDs(ctx, websiteID, batchIDs)
	if err != nil {
		return nil, err
	}
	out := make([]rollupdomain.SourceEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, rollupdomain.SourceEvent{
			EventID:        r.EventID,
			WebsiteID:      r.WebsiteID,
			SessionSeq:     r.SessionSeq,
			VisitID:        r.VisitID,
			EventType:      r.EventType,
			URLPath:        r.URLPath,
			ReferrerDomain: r.ReferrerDomain,
			Country:        r.Country,
			Region:         r.Region,
			City:           r.City,
			Browser:        r.Browser,
			OS:             r.OS,
			Device:         r.Device,
			UTMSource:      r.UTMSource,
			EventName:      r.EventName,
			CreatedAt:      r.CreatedAt,
		})
	}
	return out, nil
}

func (a *ingestBatchSourceAdapter) MarkWatermarksProcessed(ctx context.Context, batchIDs []int64) error {
	return a.reader.MarkWatermarksProcessed(ctx, batchIDs)
}

type websiteTimezoneAdapter struct {
	sites websitedomain.Repository
}

// NewWebsiteTimezoneAdapter 将 workspace.website 绑定至 analytics.rollup 时区窄口。
func NewWebsiteTimezoneAdapter(sites websitedomain.Repository) rollupdomain.WebsiteTimezoneReader {
	return &websiteTimezoneAdapter{sites: sites}
}

func (a *websiteTimezoneAdapter) GetReportTimezone(ctx context.Context, websiteID uuid.UUID) (string, error) {
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		return "", err
	}
	return site.ReportTimezone, nil
}

type websiteAccessAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewWebsiteAccessAdapter 将 workspace.website 与 iam.team 绑定至 analytics.overview 多租户鉴权窄口。
// 站点创建者及所属团队的任意合法角色（含 team-view-only）均可读取分析报表，非成员一律拒绝。
func NewWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) overviewdomain.WebsiteAccessReader {
	return &websiteAccessAdapter{sites: sites, teams: teams}
}

func (a *websiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (overviewdomain.WebsiteScope, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return overviewdomain.WebsiteScope{}, overviewdomain.ErrWebsiteForbidden
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return overviewdomain.WebsiteScope{}, overviewdomain.ErrWebsiteNotFound
		}
		return overviewdomain.WebsiteScope{}, err
	}
	if site.UserID != principalID {
		allowed := false
		if site.TeamID != nil {
			member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
			if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
				return overviewdomain.WebsiteScope{}, mErr
			}
			if mErr == nil && teamdomain.CanReadWebsite(member.Role) {
				allowed = true
			}
		}
		if !allowed && !auth.IsAdminReadInspect(ctx, principalID) {
			return overviewdomain.WebsiteScope{}, overviewdomain.ErrWebsiteForbidden
		}
	}
	return overviewdomain.WebsiteScope{
		WebsiteID:      site.ID,
		ReportTimezone: site.ReportTimezone,
	}, nil
}

type teamUserDirectoryAdapter struct {
	users userdomain.Repository
}

// NewTeamUserDirectoryAdapter 将 iam.user 仓储绑定至 iam.team 成员用户名目录窄口。
func NewTeamUserDirectoryAdapter(users userdomain.Repository) teamdomain.UserDirectoryReader {
	return &teamUserDirectoryAdapter{users: users}
}

func (a *teamUserDirectoryAdapter) FindByUsername(ctx context.Context, username string) (teamdomain.UserSummary, error) {
	u, err := a.users.FindByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return teamdomain.UserSummary{}, teamdomain.ErrTargetUserNotFound
		}
		return teamdomain.UserSummary{}, err
	}
	return teamdomain.UserSummary{
		ID:          u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		Email:       u.Email,
		Disabled:    u.Disabled,
	}, nil
}

func (a *teamUserDirectoryAdapter) FindByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]teamdomain.UserSummary, error) {
	rows, err := a.users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]teamdomain.UserSummary, len(rows))
	for _, u := range rows {
		out[u.ID] = teamdomain.UserSummary{
			ID:          u.ID,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Email:       u.Email,
			Disabled:    u.Disabled,
		}
	}
	return out, nil
}

type websiteTeamPermissionAdapter struct {
	teams teamdomain.Repository
}

// NewWebsiteTeamPermissionAdapter 将 iam.team 仓储绑定至 workspace.website 团队权限窄口。
func NewWebsiteTeamPermissionAdapter(teams teamdomain.Repository) websitedomain.TeamPermissionReader {
	return &websiteTeamPermissionAdapter{teams: teams}
}

func (a *websiteTeamPermissionAdapter) ListUserTeamIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := a.teams.ListTeamsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids, nil
}

func (a *websiteTeamPermissionAdapter) CheckTeamAccess(ctx context.Context, teamID, userID uuid.UUID) (websitedomain.TeamAccessLevel, error) {
	member, err := a.teams.FindMember(ctx, teamID, userID)
	if err != nil {
		if errors.Is(err, teamdomain.ErrMemberNotFound) {
			return websitedomain.TeamAccessNone, nil
		}
		return websitedomain.TeamAccessNone, err
	}
	if teamdomain.CanManageTeam(member.Role) {
		return websitedomain.TeamAccessManage, nil
	}
	if teamdomain.CanWriteWebsite(member.Role) {
		return websitedomain.TeamAccessWrite, nil
	}
	if teamdomain.CanReadWebsite(member.Role) {
		return websitedomain.TeamAccessRead, nil
	}
	return websitedomain.TeamAccessNone, nil
}

type websiteOwnershipDirectoryAdapter struct {
	users userdomain.Repository
	teams teamdomain.Repository
}

// NewWebsiteOwnershipDirectoryAdapter 将 iam.user 与 iam.team 绑定至 workspace.website 归属目录与过户校验窄口。
func NewWebsiteOwnershipDirectoryAdapter(users userdomain.Repository, teams teamdomain.Repository) websitedomain.OwnershipDirectoryReader {
	return &websiteOwnershipDirectoryAdapter{users: users, teams: teams}
}

func (a *websiteOwnershipDirectoryAdapter) FindUsersByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]websitedomain.OwnerSummary, error) {
	rows, err := a.users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]websitedomain.OwnerSummary, len(rows))
	for _, u := range rows {
		out[u.ID] = websitedomain.OwnerSummary{
			ID:          u.ID,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Email:       u.Email,
			Role:        u.Role,
			Disabled:    u.Disabled,
		}
	}
	return out, nil
}

func (a *websiteOwnershipDirectoryAdapter) FindUserByID(ctx context.Context, id uuid.UUID) (websitedomain.OwnerSummary, error) {
	u, err := a.users.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return websitedomain.OwnerSummary{}, websitedomain.ErrInvalidTargetUser
		}
		return websitedomain.OwnerSummary{}, err
	}
	return websitedomain.OwnerSummary{
		ID:          u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		Email:       u.Email,
		Role:        u.Role,
		Disabled:    u.Disabled,
	}, nil
}

func (a *websiteOwnershipDirectoryAdapter) FindTeamsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]websitedomain.TeamSummary, error) {
	rows, err := a.teams.ListTeamsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]websitedomain.TeamSummary, len(rows))
	for _, t := range rows {
		out[t.ID] = websitedomain.TeamSummary{
			ID:   t.ID,
			Name: t.Name,
		}
	}
	return out, nil
}

func (a *websiteOwnershipDirectoryAdapter) TeamExists(ctx context.Context, teamID uuid.UUID) (bool, error) {
	_, err := a.teams.FindTeamByID(ctx, teamID)
	if err != nil {
		if errors.Is(err, teamdomain.ErrTeamNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

type teamWebsitePortAdapter struct {
	sites websitedomain.Repository
	users userdomain.Repository
}

// NewTeamWebsitePortAdapter 将 workspace.website 绑定至 iam.team 托管站点统计、列表与解散解绑窄口。
func NewTeamWebsitePortAdapter(sites websitedomain.Repository, users userdomain.Repository) teamdomain.TeamWebsitePort {
	return &teamWebsitePortAdapter{sites: sites, users: users}
}

func (a *teamWebsitePortAdapter) CountByTeamIDs(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	return a.sites.CountByTeamIDs(ctx, teamIDs)
}

func (a *teamWebsitePortAdapter) ListByTeam(ctx context.Context, teamID uuid.UUID) ([]teamdomain.TeamWebsiteItem, error) {
	sites, err := a.sites.ListByTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if len(sites) == 0 {
		return []teamdomain.TeamWebsiteItem{}, nil
	}
	userIDs := make([]uuid.UUID, 0, len(sites))
	seen := make(map[uuid.UUID]struct{}, len(sites))
	for _, s := range sites {
		if _, ok := seen[s.UserID]; !ok {
			seen[s.UserID] = struct{}{}
			userIDs = append(userIDs, s.UserID)
		}
	}
	usersRows, err := a.users.FindByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	usersMap := make(map[uuid.UUID]userdomain.User, len(usersRows))
	for _, u := range usersRows {
		usersMap[u.ID] = u
	}
	out := make([]teamdomain.TeamWebsiteItem, 0, len(sites))
	for _, s := range sites {
		u := usersMap[s.UserID]
		out = append(out, teamdomain.TeamWebsiteItem{
			ID:               s.ID,
			Name:             s.Name,
			Domain:           s.Domain,
			UserID:           s.UserID,
			OwnerUsername:    u.Username,
			OwnerDisplayName: u.DisplayName,
			ShareID:          s.ShareID,
			CreatedAt:        s.CreatedAt,
		})
	}
	return out, nil
}

func (a *teamWebsitePortAdapter) DetachTeam(ctx context.Context, teamID uuid.UUID, updatedAt time.Time) (int64, error) {
	return a.sites.DetachTeam(ctx, teamID, updatedAt)
}

type shareSiteAccessAdapter struct {
	sites websitedomain.Repository
}

// NewShareSiteAccessAdapter 将 workspace.website 绑定至 analytics.overview 公开分享只读窄口。
func NewShareSiteAccessAdapter(sites websitedomain.Repository) overviewdomain.ShareSiteAccessReader {
	return &shareSiteAccessAdapter{sites: sites}
}

func (a *shareSiteAccessAdapter) ResolveByShareID(ctx context.Context, shareID string) (overviewdomain.ShareScope, error) {
	site, err := a.sites.FindByShareID(ctx, shareID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return overviewdomain.ShareScope{}, overviewdomain.ErrWebsiteNotFound
		}
		return overviewdomain.ShareScope{}, err
	}
	return overviewdomain.ShareScope{
		WebsiteID:      site.ID,
		Name:           site.Name,
		Domain:         site.Domain,
		ReportTimezone: site.ReportTimezone,
		ShareID:        site.ShareID,
	}, nil
}

type webembedShareReaderAdapter struct {
	sites websitedomain.Repository
}

// NewWebembedShareReaderAdapter 将 workspace.website 绑定至 platform.webembed 分享 OG 元数据窄口。
func NewWebembedShareReaderAdapter(sites websitedomain.Repository) webembeddomain.ShareSiteReader {
	return &webembedShareReaderAdapter{sites: sites}
}

func (a *webembedShareReaderAdapter) FindShareMetadata(ctx context.Context, shareID string) (webembeddomain.ShareMetadata, error) {
	site, err := a.sites.FindByShareID(ctx, shareID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return webembeddomain.ShareMetadata{}, webembeddomain.ErrShareNotFound
		}
		return webembeddomain.ShareMetadata{}, err
	}
	return webembeddomain.ShareMetadata{
		WebsiteID: site.ID,
		Name:      site.Name,
		Domain:    site.Domain,
		ShareID:   site.ShareID,
	}, nil
}

type webembedSiteBrandReaderAdapter struct {
	source config.Source[settingsdomain.RuntimeSettings]
}

// NewWebembedSiteBrandReaderAdapter 将 platform.settings 动态站点品牌配置绑定至 platform.webembed 窄口。
func NewWebembedSiteBrandReaderAdapter(store *settingscmd.SettingsStore) webembeddomain.SiteBrandReader {
	return &webembedSiteBrandReaderAdapter{source: store.Source()}
}

func (a *webembedSiteBrandReaderAdapter) CurrentSiteBrand() webembeddomain.SiteBrandMeta {
	if a.source == nil {
		return webembeddomain.SiteBrandMeta{SiteName: "Umami"}
	}
	s := a.source()
	return webembeddomain.SiteBrandMeta{
		SiteName:       s.SiteName,
		SiteSubtitle:   s.SiteSubtitle,
		SiteFaviconURL: s.SiteFaviconURL,
		SiteURL:        s.SiteURL,
	}
}

type reportWebsiteAccessAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewReportWebsiteAccessAdapter 将 workspace.website 与 iam.team 绑定至 analytics.report 多租户鉴权窄口。
func NewReportWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) reportdomain.WebsiteAccessReader {
	return &reportWebsiteAccessAdapter{sites: sites, teams: teams}
}

func (a *reportWebsiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (reportdomain.WebsiteScope, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return reportdomain.WebsiteScope{}, reportdomain.ErrWebsiteForbidden
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return reportdomain.WebsiteScope{}, reportdomain.ErrWebsiteNotFound
		}
		return reportdomain.WebsiteScope{}, err
	}
	if site.UserID != principalID {
		allowed := false
		if site.TeamID != nil {
			member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
			if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
				return reportdomain.WebsiteScope{}, mErr
			}
			if mErr == nil && teamdomain.CanReadWebsite(member.Role) {
				allowed = true
			}
		}
		if !allowed && !auth.IsAdminReadInspect(ctx, principalID) {
			return reportdomain.WebsiteScope{}, reportdomain.ErrWebsiteForbidden
		}
	}
	return reportdomain.WebsiteScope{
		WebsiteID:      site.ID,
		ReportTimezone: site.ReportTimezone,
	}, nil
}

type apiKeyUserStatusAdapter struct {
	users userdomain.Repository
}

// NewAPIKeyUserStatusAdapter 将 iam.user 仓储绑定至 iam.apikey 归属用户启用状态窄口。
func NewAPIKeyUserStatusAdapter(users userdomain.Repository) apikeydomain.UserStatusReader {
	return &apiKeyUserStatusAdapter{users: users}
}

func (a *apiKeyUserStatusAdapter) GetActiveUserRole(ctx context.Context, userID uuid.UUID) (string, bool, error) {
	u, err := a.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	if u.Disabled {
		return "", false, nil
	}
	return u.Role, true, nil
}

type segmentWebsitePermissionAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewSegmentWebsitePermissionAdapter 将 workspace.website 与 iam.team 绑定至 workspace.segment 多租户权限窄口。
func NewSegmentWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) segmentdomain.WebsitePermissionReader {
	return &segmentWebsitePermissionAdapter{sites: sites, teams: teams}
}

func (a *segmentWebsitePermissionAdapter) CheckWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (segmentdomain.AccessLevel, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return segmentdomain.AccessNone, nil
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return segmentdomain.AccessNone, nil
		}
		return segmentdomain.AccessNone, err
	}
	if site.UserID == principalID {
		return segmentdomain.AccessWrite, nil
	}
	if site.TeamID != nil {
		member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
		if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
			return segmentdomain.AccessNone, mErr
		}
		if mErr == nil {
			if teamdomain.CanWriteWebsite(member.Role) {
				return segmentdomain.AccessWrite, nil
			}
			if teamdomain.CanReadWebsite(member.Role) {
				return segmentdomain.AccessRead, nil
			}
		}
	}
	if auth.IsAdminReadInspect(ctx, principalID) {
		return segmentdomain.AccessRead, nil
	}
	return segmentdomain.AccessNone, nil
}

type linkWebsitePermissionAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewLinkWebsitePermissionAdapter 将 workspace.website 与 iam.team 绑定至 workspace.link 站点读写权限窄口。
func NewLinkWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) linkdomain.WebsitePermissionReader {
	return &linkWebsitePermissionAdapter{sites: sites, teams: teams}
}

func (a *linkWebsitePermissionAdapter) ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (linkdomain.AccessLevel, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return linkdomain.AccessNone, nil
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return linkdomain.AccessNone, linkdomain.ErrWebsiteNotFound
		}
		return linkdomain.AccessNone, err
	}
	if site.UserID == principalID {
		return linkdomain.AccessWrite, nil
	}
	if site.TeamID != nil {
		member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
		if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
			return linkdomain.AccessNone, mErr
		}
		if mErr == nil {
			if teamdomain.CanWriteWebsite(member.Role) {
				return linkdomain.AccessWrite, nil
			}
			if teamdomain.CanReadWebsite(member.Role) {
				return linkdomain.AccessRead, nil
			}
		}
	}
	if auth.IsAdminReadInspect(ctx, principalID) {
		return linkdomain.AccessRead, nil
	}
	return linkdomain.AccessNone, nil
}

type boardWebsitePermissionAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewBoardWebsitePermissionAdapter 将 workspace.website 与 iam.team 绑定至 workspace.board 站点读写权限窄口。
func NewBoardWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) boarddomain.WebsitePermissionReader {
	return &boardWebsitePermissionAdapter{sites: sites, teams: teams}
}

func (a *boardWebsitePermissionAdapter) ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (boarddomain.AccessLevel, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return boarddomain.AccessNone, nil
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return boarddomain.AccessNone, boarddomain.ErrWebsiteNotFound
		}
		return boarddomain.AccessNone, err
	}
	if site.UserID == principalID {
		return boarddomain.AccessWrite, nil
	}
	if site.TeamID != nil {
		member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
		if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
			return boarddomain.AccessNone, mErr
		}
		if mErr == nil {
			if teamdomain.CanWriteWebsite(member.Role) {
				return boarddomain.AccessWrite, nil
			}
			if teamdomain.CanReadWebsite(member.Role) {
				return boarddomain.AccessRead, nil
			}
		}
	}
	if auth.IsAdminInspect(ctx, principalID) {
		return boarddomain.AccessRead, nil
	}
	return boarddomain.AccessNone, nil
}

type telemetryWebsiteLookupAdapter struct {
	inner eventdomain.WebsiteLookup
}

// NewTelemetryWebsiteLookupAdapter 复用 60s 站点短缓存校验，确保 /api/error 零同步库事务（规范 §4.3）。
func NewTelemetryWebsiteLookupAdapter(inner eventdomain.WebsiteLookup) teledomain.WebsiteLookup {
	return &telemetryWebsiteLookupAdapter{inner: inner}
}

func (a *telemetryWebsiteLookupAdapter) ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error) {
	return a.inner.ExistsActive(ctx, websiteID)
}

type vitalsWebsiteLookupAdapter struct {
	inner eventdomain.WebsiteLookup
}

// NewVitalsWebsiteLookupAdapter 复用 60s 站点短缓存校验，确保 /api/vitals 零同步库事务（规范 §4.3）。
func NewVitalsWebsiteLookupAdapter(inner eventdomain.WebsiteLookup) vitalsdomain.WebsiteLookup {
	return &vitalsWebsiteLookupAdapter{inner: inner}
}

func (a *vitalsWebsiteLookupAdapter) ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error) {
	return a.inner.ExistsActive(ctx, websiteID)
}

type experienceWebsiteAccessAdapter struct {
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewExperienceWebsiteAccessAdapter 将 workspace.website 与 iam.team 绑定至 analytics.experience 多租户鉴权窄口。
func NewExperienceWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) expdomain.WebsiteAccessReader {
	return &experienceWebsiteAccessAdapter{sites: sites, teams: teams}
}

func (a *experienceWebsiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	return a.authorize(ctx, principalID, websiteID, false)
}

func (a *experienceWebsiteAccessAdapter) AuthorizeWebsiteWrite(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	return a.authorize(ctx, principalID, websiteID, true)
}

func (a *experienceWebsiteAccessAdapter) authorize(ctx context.Context, principalID, websiteID uuid.UUID, requireWrite bool) (expdomain.WebsiteScope, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return expdomain.WebsiteScope{}, expdomain.ErrWebsiteForbidden
	}
	site, err := a.sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return expdomain.WebsiteScope{}, expdomain.ErrWebsiteNotFound
		}
		return expdomain.WebsiteScope{}, err
	}
	if site.UserID != principalID {
		allowed := false
		if site.TeamID != nil {
			member, mErr := a.teams.FindMember(ctx, *site.TeamID, principalID)
			if mErr != nil && !errors.Is(mErr, teamdomain.ErrMemberNotFound) {
				return expdomain.WebsiteScope{}, mErr
			}
			if mErr == nil {
				if requireWrite {
					allowed = teamdomain.CanWriteWebsite(member.Role)
				} else {
					allowed = teamdomain.CanReadWebsite(member.Role)
				}
			}
		}
		// 边界 2A：非成员平台管理员及显式授权 admin:analytics:read 的管理员只读密钥对他人站点仅放行只读巡检，不代改错误状态。
		if !allowed && (requireWrite || !auth.IsAdminReadInspect(ctx, principalID)) {
			return expdomain.WebsiteScope{}, expdomain.ErrWebsiteForbidden
		}
	}
	return expdomain.WebsiteScope{
		WebsiteID:      site.ID,
		ReportTimezone: site.ReportTimezone,
	}, nil
}

type experienceErrorIssueStatusAdapter struct {
	repo teledomain.Repository
}

// NewExperienceErrorIssueStatusAdapter 将 ingest.telemetry 错误状态写能力经窄口暴露给 analytics.experience，
// 保持两域基础设施包零直接导入（规范 §2.6）。
func NewExperienceErrorIssueStatusAdapter(repo teledomain.Repository) expdomain.ErrorIssueStatusWriter {
	return &experienceErrorIssueStatusAdapter{repo: repo}
}

func (a *experienceErrorIssueStatusAdapter) SetIssueStatus(
	ctx context.Context,
	websiteID, issueID uuid.UUID,
	status string,
) (expdomain.ErrorIssueItem, error) {
	issue, err := a.repo.UpdateErrorIssueStatus(ctx, websiteID, issueID, status)
	if err != nil {
		if errors.Is(err, teledomain.ErrIssueNotFound) {
			return expdomain.ErrorIssueItem{}, expdomain.ErrIssueNotFound
		}
		if errors.Is(err, teledomain.ErrInvalidStatus) {
			return expdomain.ErrorIssueItem{}, expdomain.ErrInvalidIssueStatus
		}
		return expdomain.ErrorIssueItem{}, err
	}
	return expdomain.ErrorIssueItem{
		ID:              issue.ID,
		WebsiteID:       issue.WebsiteID,
		Fingerprint:     issue.Fingerprint,
		Name:            issue.Name,
		Message:         issue.Message,
		NormalizedStack: issue.NormalizedStack,
		Status:          issue.Status,
		Occurrences:     issue.Occurrences,
		FirstSeenAt:     issue.FirstSeenAt,
		LastSeenAt:      issue.LastSeenAt,
		LastURLPath:     issue.LastURLPath,
		LastRelease:     issue.LastRelease,
	}, nil
}

type settingsStepUpVerifierAdapter struct {
	repo secdomain.Repository
}

// NewSettingsStepUpVerifierAdapter 将 iam.security 的 2FA 状态与一次性票消费绑定至 platform.settings 窄口。
func NewSettingsStepUpVerifierAdapter(repo secdomain.Repository) settingsdomain.StepUpVerifier {
	return &settingsStepUpVerifierAdapter{repo: repo}
}

func (a *settingsStepUpVerifierAdapter) HasActive2FA(ctx context.Context, userID uuid.UUID) (bool, error) {
	rec, err := a.repo.FindTOTPByUser(ctx, userID)
	if err != nil {
		if errors.Is(err, secdomain.ErrTOTPNotEnrolled) {
			return false, nil
		}
		return false, err
	}
	return rec.Enabled, nil
}

func (a *settingsStepUpVerifierAdapter) ConsumeStepUp(ctx context.Context, userID uuid.UUID, scene, rawTicket string, now time.Time) (bool, error) {
	if strings.TrimSpace(rawTicket) == "" {
		return false, nil
	}
	affected, err := a.repo.ConsumeStepUpTicket(ctx, userID, scene, secdomain.HashToken(rawTicket), now)
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

type userPasswordHasherAdapter struct {
	hasher *authncrypto.Argon2idHasher
}

// NewUserPasswordHasherAdapter 将 iam.authn 的 Argon2id 散列器绑定至 iam.user 窄口。
func NewUserPasswordHasherAdapter(hasher *authncrypto.Argon2idHasher) userdomain.PasswordHasher {
	return &userPasswordHasherAdapter{hasher: hasher}
}

func (a *userPasswordHasherAdapter) Hash(plain string) (string, error) {
	return a.hasher.Hash(plain)
}

func (a *userPasswordHasherAdapter) Verify(plain, encoded string) (bool, error) {
	return a.hasher.Verify(plain, encoded)
}

type userSessionRevokerAdapter struct {
	sessions authndomain.SessionRepository
}

// NewUserSessionRevokerAdapter 将 iam.authn 会话仓储绑定至 iam.user 吊销窄口，确保停用与改密即时失效旧会话。
func NewUserSessionRevokerAdapter(sessions authndomain.SessionRepository) userdomain.SessionRevoker {
	return &userSessionRevokerAdapter{sessions: sessions}
}

func (a *userSessionRevokerAdapter) RevokeAllByPrincipal(ctx context.Context, principalID uuid.UUID, now time.Time) error {
	return a.sessions.RevokeAllByPrincipal(ctx, principalID, now)
}

func (a *userSessionRevokerAdapter) RevokeOtherByPrincipal(ctx context.Context, principalID uuid.UUID, keepSessionNo string, now time.Time) error {
	return a.sessions.RevokeOtherByPrincipal(ctx, principalID, keepSessionNo, now)
}

type authnUserRegistrarAdapter struct {
	users userdomain.Repository
}

// NewAuthnUserRegistrarAdapter 将 iam.user 创建能力绑定至 iam.authn 自助注册窄口。
func NewAuthnUserRegistrarAdapter(users userdomain.Repository) authndomain.UserRegistrar {
	return &authnUserRegistrarAdapter{users: users}
}

func (a *authnUserRegistrarAdapter) CreateStandardUser(ctx context.Context, id uuid.UUID, username, passwordHash string, now time.Time) error {
	err := a.users.Create(ctx, userdomain.User{
		ID:           id,
		Username:     username,
		PasswordHash: passwordHash,
		Role:         userdomain.RoleUser,
		Disabled:     false,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if errors.Is(err, userdomain.ErrUsernameConflict) {
		return authndomain.ErrUsernameConflict
	}
	return err
}

type oidcUserProvisionerAdapter struct {
	users userdomain.Repository
}

// NewOIDCUserProvisionerAdapter 将 iam.user 仓储绑定至 iam.authn 的 OIDC 自动建号与账号绑定窄口。
func NewOIDCUserProvisionerAdapter(users userdomain.Repository) authndomain.OIDCUserProvisioner {
	return &oidcUserProvisionerAdapter{users: users}
}

func (a *oidcUserProvisionerAdapter) ResolveOrProvisionOIDCUser(
	ctx context.Context,
	profile authndomain.OIDCExternalProfile,
	policy authndomain.OIDCProvisionPolicy,
	now time.Time,
) (authndomain.OIDCProvisionResult, error) {
	ident, err := a.users.FindIdentityBySubject(ctx, profile.Provider, profile.Issuer, profile.Subject)
	if err == nil {
		if uErr := a.users.UpdateIdentityProfile(
			ctx,
			profile.Provider,
			profile.Issuer,
			profile.Subject,
			profile.Email,
			profile.EmailVerified,
			profile.DisplayName,
			profile.AvatarURL,
			now,
		); uErr != nil {
			return authndomain.OIDCProvisionResult{}, uErr
		}
		if pErr := a.users.UpdateUserProfile(
			ctx,
			ident.UserID,
			profile.DisplayName,
			profile.Email,
			profile.EmailVerified,
			profile.AvatarURL,
			now,
		); pErr != nil {
			return authndomain.OIDCProvisionResult{}, pErr
		}
		u, fErr := a.users.FindByID(ctx, ident.UserID)
		if fErr != nil {
			return authndomain.OIDCProvisionResult{}, fErr
		}
		if policy.PromoteToAdmin && u.Role != userdomain.RoleAdmin {
			if rErr := a.users.UpdateUserRole(ctx, u.ID, userdomain.RoleAdmin, now); rErr != nil {
				return authndomain.OIDCProvisionResult{}, rErr
			}
			u.Role = userdomain.RoleAdmin
		}
		return authndomain.OIDCProvisionResult{
			UserID:   u.ID,
			Username: u.Username,
			Role:     u.Role,
			Disabled: u.Disabled,
		}, nil
	}
	if !errors.Is(err, userdomain.ErrIdentityNotFound) {
		return authndomain.OIDCProvisionResult{}, err
	}

	// 已验证邮箱自动认领：仅当上游明确返回 email_verified=true、本地恰好存在唯一同邮箱账号且尚未绑定同提供方外部主体时，
	// 自动完成绑定并同步昵称/头像，避免已存在的 admin 或历史账号重复建号，同时杜绝未验证邮箱劫持风险。
	if profile.EmailVerified && strings.TrimSpace(profile.Email) != "" {
		matches, emailErr := a.users.FindByEmail(ctx, strings.TrimSpace(profile.Email))
		if emailErr != nil {
			return authndomain.OIDCProvisionResult{}, emailErr
		}
		if len(matches) == 1 {
			candidate := matches[0]
			existingIdents, idListErr := a.users.ListIdentitiesByUserID(ctx, candidate.ID)
			if idListErr != nil {
				return authndomain.OIDCProvisionResult{}, idListErr
			}
			alreadyLinkedSameProvider := false
			for _, ex := range existingIdents {
				if ex.Provider == profile.Provider {
					alreadyLinkedSameProvider = true
					break
				}
			}
			if !alreadyLinkedSameProvider {
				identID, idErr := userdomain.NewUserID()
				if idErr != nil {
					return authndomain.OIDCProvisionResult{}, idErr
				}
				if cErr := a.users.CreateIdentity(ctx, userdomain.UserIdentity{
					ID:            identID,
					UserID:        candidate.ID,
					Provider:      profile.Provider,
					Issuer:        profile.Issuer,
					Subject:       profile.Subject,
					Email:         profile.Email,
					EmailVerified: profile.EmailVerified,
					DisplayName:   profile.DisplayName,
					AvatarURL:     profile.AvatarURL,
					CreatedAt:     now,
					UpdatedAt:     now,
				}); cErr != nil {
					if errors.Is(cErr, userdomain.ErrIdentityAlreadyLinked) {
						return authndomain.OIDCProvisionResult{}, authndomain.ErrOIDCIdentityConflict
					}
					return authndomain.OIDCProvisionResult{}, cErr
				}
				if pErr := a.users.UpdateUserProfile(
					ctx,
					candidate.ID,
					profile.DisplayName,
					profile.Email,
					profile.EmailVerified,
					profile.AvatarURL,
					now,
				); pErr != nil {
					return authndomain.OIDCProvisionResult{}, pErr
				}
				if policy.PromoteToAdmin && candidate.Role != userdomain.RoleAdmin {
					if rErr := a.users.UpdateUserRole(ctx, candidate.ID, userdomain.RoleAdmin, now); rErr != nil {
						return authndomain.OIDCProvisionResult{}, rErr
					}
					candidate.Role = userdomain.RoleAdmin
				}
				return authndomain.OIDCProvisionResult{
					UserID:   candidate.ID,
					Username: candidate.Username,
					Role:     candidate.Role,
					Disabled: candidate.Disabled,
				}, nil
			}
		}
	}

	if !policy.AllowAutoProvision {
		return authndomain.OIDCProvisionResult{}, authndomain.ErrOIDCAutoProvisionOff
	}

	// 预先探查候选用户名唯一性，避免在 PostgreSQL 事务内触发唯一键异常导致整个事务进入 aborted 状态。
	candidates := userdomain.SanitizeOIDCUsernameCandidates(profile.PreferredUsername, profile.Email, profile.Subject)
	chosenUsername := ""
	for _, cand := range candidates {
		_, findErr := a.users.FindByUsername(ctx, cand)
		if errors.Is(findErr, userdomain.ErrUserNotFound) {
			chosenUsername = cand
			break
		}
		if findErr != nil {
			return authndomain.OIDCProvisionResult{}, findErr
		}
	}
	if chosenUsername == "" {
		uidSuffix, idErr := userdomain.NewUserID()
		if idErr != nil {
			return authndomain.OIDCProvisionResult{}, idErr
		}
		chosenUsername = "sso_" + strings.ReplaceAll(uidSuffix.String(), "-", "")[:16]
	}

	userID, err := userdomain.NewUserID()
	if err != nil {
		return authndomain.OIDCProvisionResult{}, err
	}
	identID, err := userdomain.NewUserID()
	if err != nil {
		return authndomain.OIDCProvisionResult{}, err
	}
	role := userdomain.RoleUser
	if policy.DefaultRole == userdomain.RoleViewOnly {
		role = userdomain.RoleViewOnly
	}
	if policy.PromoteToAdmin {
		role = userdomain.RoleAdmin
	}

	if err := a.users.Create(ctx, userdomain.User{
		ID:            userID,
		Username:      chosenUsername,
		PasswordHash:  "",
		Role:          role,
		Disabled:      false,
		DisplayName:   profile.DisplayName,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		return authndomain.OIDCProvisionResult{}, err
	}
	if err := a.users.CreateIdentity(ctx, userdomain.UserIdentity{
		ID:            identID,
		UserID:        userID,
		Provider:      profile.Provider,
		Issuer:        profile.Issuer,
		Subject:       profile.Subject,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		DisplayName:   profile.DisplayName,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		if errors.Is(err, userdomain.ErrIdentityAlreadyLinked) {
			return authndomain.OIDCProvisionResult{}, authndomain.ErrOIDCIdentityConflict
		}
		return authndomain.OIDCProvisionResult{}, err
	}
	return authndomain.OIDCProvisionResult{
		UserID:   userID,
		Username: chosenUsername,
		Role:     role,
		Disabled: false,
	}, nil
}

func (a *oidcUserProvisionerAdapter) LinkOIDCIdentity(
	ctx context.Context,
	userID uuid.UUID,
	profile authndomain.OIDCExternalProfile,
	now time.Time,
) error {
	existing, err := a.users.FindIdentityBySubject(ctx, profile.Provider, profile.Issuer, profile.Subject)
	if err == nil {
		if existing.UserID != userID {
			return authndomain.ErrOIDCIdentityConflict
		}
		if err := a.users.UpdateIdentityProfile(
			ctx,
			profile.Provider,
			profile.Issuer,
			profile.Subject,
			profile.Email,
			profile.EmailVerified,
			profile.DisplayName,
			profile.AvatarURL,
			now,
		); err != nil {
			return err
		}
		return a.users.UpdateUserProfile(
			ctx,
			userID,
			profile.DisplayName,
			profile.Email,
			profile.EmailVerified,
			profile.AvatarURL,
			now,
		)
	}
	if !errors.Is(err, userdomain.ErrIdentityNotFound) {
		return err
	}

	ownIdents, err := a.users.ListIdentitiesByUserID(ctx, userID)
	if err != nil {
		return err
	}
	for _, ident := range ownIdents {
		if ident.Provider == profile.Provider && ident.Issuer == profile.Issuer && ident.Subject != profile.Subject {
			return authndomain.ErrOIDCIdentityConflict
		}
	}

	identID, err := userdomain.NewUserID()
	if err != nil {
		return err
	}
	if err := a.users.CreateIdentity(ctx, userdomain.UserIdentity{
		ID:            identID,
		UserID:        userID,
		Provider:      profile.Provider,
		Issuer:        profile.Issuer,
		Subject:       profile.Subject,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		DisplayName:   profile.DisplayName,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		if errors.Is(err, userdomain.ErrIdentityAlreadyLinked) {
			return authndomain.ErrOIDCIdentityConflict
		}
		return err
	}
	return a.users.UpdateUserProfile(
		ctx,
		userID,
		profile.DisplayName,
		profile.Email,
		profile.EmailVerified,
		profile.AvatarURL,
		now,
	)
}

type authnRegistrationPolicyAdapter struct {
	source config.Source[settingsdomain.RuntimeSettings]
}

// NewAuthnRegistrationPolicyAdapter 将 platform.settings 动态策略源绑定至 iam.authn 自助注册策略窄口。
func NewAuthnRegistrationPolicyAdapter(store *settingscmd.SettingsStore) authndomain.RegistrationPolicyReader {
	return &authnRegistrationPolicyAdapter{source: store.Source()}
}

func (a *authnRegistrationPolicyAdapter) AllowPublicRegistration() bool {
	if a.source == nil {
		return false
	}
	return a.source().AllowPublicRegistration
}

type authnOIDCPolicyAdapter struct {
	source config.Source[settingsdomain.RuntimeSettings]
}

// NewAuthnOIDCPolicyAdapter 将 platform.settings 动态 OIDC 自动建号与默认角色策略绑定至 iam.authn 窄口。
func NewAuthnOIDCPolicyAdapter(store *settingscmd.SettingsStore) authndomain.OIDCPolicyReader {
	return &authnOIDCPolicyAdapter{source: store.Source()}
}

func (a *authnOIDCPolicyAdapter) OIDCAutoProvision() bool {
	if a.source == nil {
		return true
	}
	return a.source().OIDCAutoProvision
}

func (a *authnOIDCPolicyAdapter) OIDCDefaultRole() string {
	if a.source == nil {
		return "user"
	}
	return a.source().OIDCDefaultRole
}

type eventRateLimitAdapter struct {
	source config.Source[settingsdomain.RuntimeSettings]
}

// NewEventRateLimitAdapter 将 platform.settings 单站点限流阈值绑定至 ingest.event 动态读取窄口。
func NewEventRateLimitAdapter(store *settingscmd.SettingsStore) eventdomain.RateLimitSource {
	return &eventRateLimitAdapter{source: store.Source()}
}

func (a *eventRateLimitAdapter) MaxEventsPerMinute() int {
	if a.source == nil {
		return settingsdomain.DefaultRuntimeSettings().MaxEventsPerMinutePerSite
	}
	return a.source().MaxEventsPerMinutePerSite
}

type websiteDataPurgerAdapter struct {
	events  eventdomain.EventPurger
	tele    teledomain.TelemetryPurger
	vitals  vitalsdomain.VitalsPurger
	rollups rollupdomain.RollupPurger
}

// NewWebsiteDataPurgerAdapter 将各数据拥有座的按站点清理窄口绑定至 workspace.website 重置契约。
func NewWebsiteDataPurgerAdapter(
	events eventdomain.EventPurger,
	tele teledomain.TelemetryPurger,
	vitals vitalsdomain.VitalsPurger,
	rollups rollupdomain.RollupPurger,
) websitedomain.WebsiteDataPurger {
	return &websiteDataPurgerAdapter{
		events:  events,
		tele:    tele,
		vitals:  vitals,
		rollups: rollups,
	}
}

func (a *websiteDataPurgerAdapter) PurgeWebsiteDataTx(txCtx context.Context, websiteID uuid.UUID) error {
	if _, err := a.rollups.PurgeWebsiteRollups(txCtx, websiteID); err != nil {
		return err
	}
	if _, err := a.events.PurgeWebsiteEvents(txCtx, websiteID); err != nil {
		return err
	}
	if _, err := a.tele.PurgeWebsiteTelemetry(txCtx, websiteID); err != nil {
		return err
	}
	if _, err := a.vitals.PurgeWebsiteVitals(txCtx, websiteID); err != nil {
		return err
	}
	return nil
}

type retentionPurgerAdapter struct {
	txMgr   database.TransactionManager
	events  eventdomain.EventPurger
	tele    teledomain.TelemetryPurger
	vitals  vitalsdomain.VitalsPurger
	rollups rollupdomain.RollupPurger
}

// NewRetentionPurgerAdapter 将各数据拥有座的过期清理契约绑定至 platform.settings 数据保留期 GC 窄口。
// 每个数据座使用独立短事务清理，避免长事务阻塞写入与锁表。
func NewRetentionPurgerAdapter(
	txMgr database.TransactionManager,
	events eventdomain.EventPurger,
	tele teledomain.TelemetryPurger,
	vitals vitalsdomain.VitalsPurger,
	rollups rollupdomain.RollupPurger,
) settingsdomain.RetentionPurger {
	return &retentionPurgerAdapter{
		txMgr:   txMgr,
		events:  events,
		tele:    tele,
		vitals:  vitals,
		rollups: rollups,
	}
}

const (
	retentionEventBatchSize   int32 = 5000
	retentionRollupBatchSize  int32 = 10000
	retentionMaxBatchesPerRun       = 20
	retentionBackfillLimit    int32 = 500
)

func (a *retentionPurgerAdapter) resolveEffectiveCutoffs(
	ctx context.Context,
	policy settingsdomain.RetentionPolicy,
) (detailCutoff, dimCutoff time.Time, hourlyCutoff, summaryDay *time.Time, watermarkCapped bool, err error) {
	detailCutoff = policy.DetailCutoff.UTC()
	dimCutoff = policy.DimCutoff.UTC()
	if policy.HourlyCutoff != nil {
		h := policy.HourlyCutoff.UTC()
		hourlyCutoff = &h
	}
	if policy.SummaryLocalDayCutoff != nil {
		s := policy.SummaryLocalDayCutoff.UTC()
		summaryDay = &s
	}

	var minUnprocessed *time.Time
	if err = database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		var qErr error
		minUnprocessed, qErr = a.events.GetMinUnprocessedWatermarkCreatedAt(txCtx)
		return qErr
	}); err != nil {
		return detailCutoff, dimCutoff, hourlyCutoff, summaryDay, false, err
	}

	// 汇总水位护栏：禁止清理尚未汇总进日/小时位图的原始事件，防止漏计总 PV/UV。
	if minUnprocessed != nil {
		guard := minUnprocessed.UTC()
		if guard.Before(detailCutoff) {
			detailCutoff = guard
			watermarkCapped = true
		}
		if guard.Before(dimCutoff) {
			dimCutoff = guard
			watermarkCapped = true
		}
		if hourlyCutoff != nil && guard.Before(*hourlyCutoff) {
			g := guard
			hourlyCutoff = &g
			watermarkCapped = true
		}
		if summaryDay != nil {
			safeGuardDay := time.Date(guard.Year(), guard.Month(), guard.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
			if safeGuardDay.Before(*summaryDay) {
				summaryDay = &safeGuardDay
				watermarkCapped = true
			}
		}
	}
	return detailCutoff, dimCutoff, hourlyCutoff, summaryDay, watermarkCapped, nil
}

func (a *retentionPurgerAdapter) PreviewRetentionPurge(ctx context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCPreview, error) {
	detailCutoff, dimCutoff, hourlyCutoff, summaryDay, capped, err := a.resolveEffectiveCutoffs(ctx, policy)
	if err != nil {
		return settingsdomain.RetentionGCPreview{}, err
	}
	out := settingsdomain.RetentionGCPreview{
		DetailRetentionDays:     policy.DetailRetentionDays,
		DimRetentionDays:        policy.DimRetentionDays,
		HourlyRetentionDays:     policy.HourlyRetentionDays,
		SummaryRetentionDays:    policy.SummaryRetentionDays,
		DetailCutoff:            policy.DetailCutoff.UTC(),
		EffectiveDetailCutoff:   detailCutoff,
		DimCutoff:               dimCutoff,
		HourlyCutoff:            hourlyCutoff,
		SummaryLocalDayCutoff:   summaryDay,
		UnprocessedWatermarkCap: capped,
	}

	if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		evCnt, seqCnt, qErr := a.events.PreviewExpiredEvents(txCtx, detailCutoff, policy.SessionSaltCutoff)
		if qErr != nil {
			return qErr
		}
		out.EventsToDelete = evCnt
		out.SessionSeqToDelete = seqCnt
		return nil
	}); err != nil {
		return out, err
	}

	if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		rc, qErr := a.rollups.PreviewRollupRetention(txCtx, dimCutoff, detailCutoff, hourlyCutoff, summaryDay)
		if qErr != nil {
			return qErr
		}
		out.DimRowsToDelete = rc.DimRowsToDelete
		out.VisitRowsToDelete = rc.VisitRowsToDelete
		out.HourlyRowsToDelete = rc.HourlyRowsToDelete
		out.DailyRowsToFold = rc.DailyRowsToFold
		out.DailyRowsPreserved = rc.DailyRowsPreserved
		out.ArchiveSitesCount = rc.ArchiveSitesCount
		return nil
	}); err != nil {
		return out, err
	}

	if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		tCnt, qErr := a.tele.CountExpiredTelemetry(txCtx, detailCutoff)
		if qErr != nil {
			return qErr
		}
		out.TelemetryToDelete = tCnt
		vCnt, qErr := a.vitals.CountExpiredVitals(txCtx, detailCutoff)
		if qErr != nil {
			return qErr
		}
		out.VitalsToDelete = vCnt
		return nil
	}); err != nil {
		return out, err
	}

	return out, nil
}

func (a *retentionPurgerAdapter) RunRetentionPurge(ctx context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCReport, error) {
	detailCutoff, dimCutoff, hourlyCutoff, summaryDay, capped, err := a.resolveEffectiveCutoffs(ctx, policy)
	if err != nil {
		return settingsdomain.RetentionGCReport{Cutoff: policy.DetailCutoff.UTC()}, err
	}
	rep := settingsdomain.RetentionGCReport{
		Cutoff:                  policy.DetailCutoff.UTC(),
		EffectiveDetailCutoff:   detailCutoff,
		UnprocessedWatermarkCap: capped,
	}

	// 1. 清理明细前先对缺失访次统计的存量历史日行做无损回填，避免清理原始事件后 6 项核心指标缺失。
	backfillMaxDay := time.Date(detailCutoff.Year(), detailCutoff.Month(), detailCutoff.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	var missingRows []rollupdomain.MissingDailyVisitRow
	if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		var qErr error
		missingRows, qErr = a.rollups.ListDailyRowsMissingVisitStats(txCtx, backfillMaxDay, retentionBackfillLimit)
		return qErr
	}); err != nil {
		return rep, err
	}
	for _, row := range missingRows {
		loc, locErr := time.LoadLocation(row.ReportTimezone)
		if locErr != nil {
			loc = time.UTC
		}
		dayStart := time.Date(row.LocalDay.Year(), row.LocalDay.Month(), row.LocalDay.Day(), 0, 0, 0, 0, loc).UTC()
		dayEnd := time.Date(row.LocalDay.Year(), row.LocalDay.Month(), row.LocalDay.Day()+1, 0, 0, 0, 0, loc).UTC()
		var visits, bounces, durSec int64
		if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
			var cErr error
			visits, bounces, durSec, cErr = a.events.ComputeDailyVisitStatsForWindow(txCtx, row.WebsiteID, dayStart, dayEnd)
			return cErr
		}); err != nil {
			return rep, err
		}
		if visits <= 0 {
			continue
		}
		if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
			updated, uErr := a.rollups.ApplyDailyVisitStatsBackfill(txCtx, row.WebsiteID, row.LocalDay, visits, bounces, durSec, policy.Now)
			if uErr != nil {
				return uErr
			}
			rep.BackfilledDailyRows += updated
			return nil
		}); err != nil {
			return rep, err
		}
	}

	// 2. 分批独立短事务清理超期原始事件，规避单事务删除数十万行导致的锁表与 WAL 突刺。
	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
			var dErr error
			n, dErr = a.events.PurgeExpiredWebsiteEventsBatch(txCtx, detailCutoff, retentionEventBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.EventsDeleted += n
		if n < int64(retentionEventBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	// 3. 清理已汇总的旧批次水位与超期月盐会话映射（严禁触碰 ingest_site_seq_counter）。
	if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
		wmDel, seqDel, dErr := a.events.PurgeExpiredWatermarksAndSessionSeq(txCtx, detailCutoff, policy.SessionSaltCutoff)
		if dErr != nil {
			return dErr
		}
		rep.WatermarksDeleted = wmDel
		rep.SessionSeqDeleted = seqDel
		return nil
	}); err != nil {
		return rep, err
	}

	// 4. 按 90 天热窗口短事务分批清理维度小时位图，按明细窗口清理访次摘要。
	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
			var dErr error
			n, dErr = a.rollups.PurgeExpiredDimHourlyBatch(txCtx, dimCutoff, retentionRollupBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.DimRowsDeleted += n
		if n < int64(retentionRollupBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
			var dErr error
			n, dErr = a.rollups.PurgeExpiredVisitSummaryBatch(txCtx, detailCutoff, retentionRollupBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.VisitRowsDeleted += n
		if n < int64(retentionRollupBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	// 5. 按需清理超期 UTC 小时位图（hourly_summary_retention_days > 0 时生效）。
	if hourlyCutoff != nil {
		if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
			n, dErr := a.rollups.PurgeExpiredUTCHourly(txCtx, *hourlyCutoff)
			if dErr != nil {
				return dErr
			}
			rep.HourlyRowsDeleted = n
			return nil
		}); err != nil {
			return rep, err
		}
	}

	// 6. 当配置了日汇总保留上限时，按站点独立短事务先原子折叠进永久总计基线再删日行，确保总 PV/精确总 UV 永不丢失。
	if summaryDay != nil {
		var siteIDs []uuid.UUID
		if err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
			var lErr error
			siteIDs, lErr = a.rollups.ListWebsitesWithExpiredSiteTZDaily(txCtx, *summaryDay)
			return lErr
		}); err != nil {
			return rep, err
		}
		for _, siteID := range siteIDs {
			if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
				folded, fErr := a.rollups.FoldExpiredSiteTZDailyForSite(txCtx, siteID, *summaryDay, policy.Now)
				if fErr != nil {
					return fErr
				}
				rep.DailyRowsFolded += folded
				return nil
			}); err != nil {
				return rep, err
			}
		}
	}
	rep.RollupsDeleted = rep.DimRowsDeleted + rep.VisitRowsDeleted + rep.HourlyRowsDeleted + rep.DailyRowsFolded

	// 7. 清理超期错误监控样本与 Core Web Vitals。
	if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
		n, dErr := a.tele.PurgeExpiredTelemetry(txCtx, detailCutoff)
		rep.TelemetryRows = n
		return dErr
	}); err != nil {
		return rep, err
	}

	if err := database.RunTx(ctx, a.txMgr, func(txCtx context.Context) error {
		n, dErr := a.vitals.PurgeExpiredVitals(txCtx, detailCutoff)
		rep.VitalsRows = n
		return dErr
	}); err != nil {
		return rep, err
	}

	return rep, nil
}

type overviewVisibleWebsitesAdapter struct {
	txMgr database.TransactionManager
	sites websitedomain.Repository
	teams teamdomain.Repository
}

// NewOverviewVisibleWebsitesAdapter 将 workspace.website 与 iam.team 绑定至可选 Umami 只读兼容层的站点列表窄口。
func NewOverviewVisibleWebsitesAdapter(
	txMgr database.TransactionManager,
	sites websitedomain.Repository,
	teams teamdomain.Repository,
) overviewdomain.VisibleWebsitesReader {
	return &overviewVisibleWebsitesAdapter{txMgr: txMgr, sites: sites, teams: teams}
}

func (a *overviewVisibleWebsitesAdapter) ListVisibleWebsites(
	ctx context.Context,
	userID uuid.UUID,
	limit, offset int32,
) ([]overviewdomain.VisibleWebsiteSummary, error) {
	var out []overviewdomain.VisibleWebsiteSummary
	err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		var rows []websitedomain.Website
		var err error
		if auth.IsAdminAnalyticsKey(ctx, userID) {
			rows, err = a.sites.ListAll(txCtx, limit, offset)
		} else {
			teams, tErr := a.teams.ListTeamsByUser(txCtx, userID)
			if tErr != nil {
				return tErr
			}
			teamIDs := make([]uuid.UUID, 0, len(teams))
			for _, t := range teams {
				teamIDs = append(teamIDs, t.ID)
			}
			rows, err = a.sites.ListVisible(txCtx, userID, teamIDs, limit, offset)
		}
		if err != nil {
			return err
		}
		out = make([]overviewdomain.VisibleWebsiteSummary, 0, len(rows))
		for _, s := range rows {
			if !auth.IsWebsiteAllowed(ctx, userID, s.ID) {
				continue
			}
			out = append(out, overviewdomain.VisibleWebsiteSummary{
				ID:             s.ID,
				Name:           s.Name,
				Domain:         s.Domain,
				ShareID:        s.ShareID,
				ReportTimezone: s.ReportTimezone,
				ResetAt:        s.ResetAt,
				CreatedAt:      s.CreatedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

type mcpAnalyticsReaderAdapter struct {
	listWebsites   *websitequery.ListWebsites
	getOverview    *overviewquery.GetOverview
	getActive      *overviewquery.GetActive
	getLifetime    *overviewquery.GetLifetime
	getMetrics     *overviewquery.GetMetrics
	listEvents     *overviewquery.ListEvents
	getEventData   *overviewquery.GetEventData
	listSegments   *segmentquery.ListSegments
	listLinks      *linkquery.ListLinks
	getExperience  *expquery.GetExperience
	runGoals       *reportquery.RunGoals
	runFunnel      *reportquery.RunFunnel
	runAttribution *reportquery.RunAttribution
	runRetention   *reportquery.RunRetention
	runJourney     *reportquery.RunJourney
}

// NewMCPAnalyticsReaderAdapter 将工作区与分析域只读用例统一绑定至 platform.mcp 消费方窄口（通则 §1.8）。
func NewMCPAnalyticsReaderAdapter(
	listWebsites *websitequery.ListWebsites,
	getOverview *overviewquery.GetOverview,
	getActive *overviewquery.GetActive,
	getLifetime *overviewquery.GetLifetime,
	getMetrics *overviewquery.GetMetrics,
	listEvents *overviewquery.ListEvents,
	getEventData *overviewquery.GetEventData,
	listSegments *segmentquery.ListSegments,
	listLinks *linkquery.ListLinks,
	getExperience *expquery.GetExperience,
	runGoals *reportquery.RunGoals,
	runFunnel *reportquery.RunFunnel,
	runAttribution *reportquery.RunAttribution,
	runRetention *reportquery.RunRetention,
	runJourney *reportquery.RunJourney,
) mcpdomain.AnalyticsReader {
	return &mcpAnalyticsReaderAdapter{
		listWebsites:   listWebsites,
		getOverview:    getOverview,
		getActive:      getActive,
		getLifetime:    getLifetime,
		getMetrics:     getMetrics,
		listEvents:     listEvents,
		getEventData:   getEventData,
		listSegments:   listSegments,
		listLinks:      listLinks,
		getExperience:  getExperience,
		runGoals:       runGoals,
		runFunnel:      runFunnel,
		runAttribution: runAttribution,
		runRetention:   runRetention,
		runJourney:     runJourney,
	}
}

func mapMCPError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, overviewdomain.ErrWebsiteNotFound),
		errors.Is(err, reportdomain.ErrWebsiteNotFound),
		errors.Is(err, expdomain.ErrWebsiteNotFound),
		errors.Is(err, linkdomain.ErrLinkNotFound),
		errors.Is(err, websitedomain.ErrWebsiteNotFound):
		return mcpdomain.ErrWebsiteNotFound
	case errors.Is(err, overviewdomain.ErrWebsiteForbidden),
		errors.Is(err, reportdomain.ErrWebsiteForbidden),
		errors.Is(err, expdomain.ErrWebsiteForbidden),
		errors.Is(err, linkdomain.ErrWebsiteForbidden),
		errors.Is(err, segmentdomain.ErrWebsiteForbidden),
		errors.Is(err, websitedomain.ErrWebsiteForbidden):
		return mcpdomain.ErrWebsiteForbidden
	case errors.Is(err, overviewdomain.ErrUnsupportedFilter),
		errors.Is(err, overviewdomain.ErrInvalidTimeRange),
		errors.Is(err, overviewdomain.ErrInvalidTimezone),
		errors.Is(err, reportdomain.ErrInvalidTimeRange),
		errors.Is(err, reportdomain.ErrInvalidTimezone),
		errors.Is(err, reportdomain.ErrInvalidReportArg),
		errors.Is(err, expdomain.ErrInvalidIssueStatus),
		errors.Is(err, linkdomain.ErrInvalidKind):
		return fmt.Errorf("%w: %w", mcpdomain.ErrInvalidArgument, err)
	default:
		return err
	}
}

func toOverviewFilters(in []mcpdomain.FilterClause) []overviewdomain.FilterClause {
	if len(in) == 0 {
		return nil
	}
	out := make([]overviewdomain.FilterClause, 0, len(in))
	for _, f := range in {
		out = append(out, overviewdomain.FilterClause{
			Column: f.Column,
			Op:     overviewdomain.OpEq,
			Value:  f.Value,
		})
	}
	return out
}

func (a *mcpAnalyticsReaderAdapter) ListVisibleWebsites(ctx context.Context, principalID uuid.UUID, limit, offset int32) ([]mcpdomain.WebsiteInfo, error) {
	var sites []websitedomain.Website
	if auth.IsAdminAnalyticsKey(ctx, principalID) {
		res, err := a.listWebsites.HandleAdminAll(ctx, 500, offset)
		if err != nil {
			return nil, mapMCPError(err)
		}
		sites = res.Items
	} else {
		rows, err := a.listWebsites.Handle(ctx, websitequery.ListWebsitesInput{
			UserID: principalID,
			Limit:  limit,
			Offset: offset,
		})
		if err != nil {
			return nil, mapMCPError(err)
		}
		sites = rows
	}
	out := make([]mcpdomain.WebsiteInfo, 0, len(sites))
	for _, s := range sites {
		if !auth.IsWebsiteAllowed(ctx, principalID, s.ID) {
			continue
		}
		out = append(out, mcpdomain.WebsiteInfo{
			ID:             s.ID,
			Name:           s.Name,
			Domain:         s.Domain,
			ReportTimezone: s.ReportTimezone,
			ShareID:        s.ShareID,
			ResetAt:        s.ResetAt,
			CreatedAt:      s.CreatedAt,
		})
		if limit > 0 && int32(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) GetOverview(ctx context.Context, params mcpdomain.OverviewQueryParams) (mcpdomain.OverviewSnapshot, error) {
	res, err := a.getOverview.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:       params.PrincipalID,
		WebsiteID:         params.WebsiteID,
		ViewerTimezone:    params.ViewerTimezone,
		Start:             params.Start,
		End:               params.End,
		AllTime:           params.AllTime,
		Filters:           toOverviewFilters(params.Filters),
		IncludeVisitStats: params.IncludeVisitStats,
	})
	if err != nil {
		return mcpdomain.OverviewSnapshot{}, mapMCPError(err)
	}
	series := make([]mcpdomain.TimeSeriesPoint, 0, len(res.Series))
	for _, pt := range res.Series {
		series = append(series, mcpdomain.TimeSeriesPoint{
			Date:      pt.Date,
			Pageviews: pt.Pageviews,
			Visitors:  pt.Visitors,
		})
	}
	return mcpdomain.OverviewSnapshot{
		Stats: mcpdomain.OverviewStats{
			WebsiteID:            res.Stats.WebsiteID,
			Timezone:             res.Stats.Timezone,
			RouteUsed:            string(res.Stats.RouteUsed),
			Pageviews:            res.Stats.Pageviews,
			Events:               res.Stats.Events,
			Visitors:             res.Stats.Visitors,
			Visits:               res.Stats.Visits,
			Bounces:              res.Stats.Bounces,
			TotalDurationSec:     res.Stats.TotalDurationSec,
			DetailCoverage:       res.Stats.DetailCoverage,
			SummarySince:         res.Stats.SummarySince,
			DetailAvailableSince: res.Stats.DetailAvailableSince,
			ArchivedBefore:       res.Stats.ArchivedBefore,
			TimezoneFallback:     res.Stats.TimezoneFallback,
		},
		Granularity: res.Granularity,
		Series:      series,
	}, nil
}

func (a *mcpAnalyticsReaderAdapter) GetActiveVisitors(ctx context.Context, principalID, websiteID uuid.UUID, now time.Time) (uint64, int, error) {
	res, err := a.getActive.Handle(ctx, principalID, websiteID, now)
	if err != nil {
		return 0, 0, mapMCPError(err)
	}
	return res.Visitors, res.WindowMinutes, nil
}

func (a *mcpAnalyticsReaderAdapter) GetLifetime(ctx context.Context, principalID, websiteID uuid.UUID) (mcpdomain.LifetimeSnapshot, error) {
	res, err := a.getLifetime.Handle(ctx, principalID, websiteID)
	if err != nil {
		return mcpdomain.LifetimeSnapshot{}, mapMCPError(err)
	}
	return mcpdomain.LifetimeSnapshot{
		WebsiteID:            res.WebsiteID,
		Timezone:             res.Timezone,
		FirstDay:             res.FirstDay,
		ArchivedBefore:       res.ArchivedBefore,
		DetailAvailableSince: res.DetailAvailableSince,
		HasArchivedHistory:   res.HasArchivedHistory,
		Pageviews:            res.Pageviews,
		Events:               res.Events,
		Visitors:             res.Visitors,
		Visits:               res.Visits,
		Bounces:              res.Bounces,
		TotalDurationSec:     res.TotalDurationSec,
	}, nil
}

func (a *mcpAnalyticsReaderAdapter) GetMetrics(ctx context.Context, params mcpdomain.MetricsQueryParams) ([]mcpdomain.MetricRow, error) {
	rows, err := a.getMetrics.Handle(ctx, overviewquery.GetMetricsInput{
		PrincipalID: params.PrincipalID,
		WebsiteID:   params.WebsiteID,
		Dimension:   params.Dimension,
		Start:       params.Start,
		End:         params.End,
		Filters:     toOverviewFilters(params.Filters),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, mapMCPError(err)
	}
	out := make([]mcpdomain.MetricRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpdomain.MetricRow{
			Value:     r.Value,
			Pageviews: r.Pageviews,
			Visitors:  r.Visitors,
			Country:   r.Country,
			Region:    r.Region,
		})
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) ListRecentEvents(ctx context.Context, principalID, websiteID uuid.UUID, start, end time.Time, limit int32) (int64, []mcpdomain.RecentEventRow, error) {
	page, err := a.listEvents.Handle(ctx, overviewquery.ListDetailsInput{
		PrincipalID: principalID,
		WebsiteID:   websiteID,
		Start:       start,
		End:         end,
		Limit:       limit,
		Offset:      0,
	})
	if err != nil {
		return 0, nil, mapMCPError(err)
	}
	out := make([]mcpdomain.RecentEventRow, 0, len(page.Items))
	for _, ev := range page.Items {
		out = append(out, mcpdomain.RecentEventRow{
			EventType:      ev.EventType,
			URLPath:        ev.URLPath,
			ReferrerDomain: ev.ReferrerDomain,
			Browser:        ev.Browser,
			OS:             ev.OS,
			Device:         ev.Device,
			Country:        ev.Country,
			Region:         ev.Region,
			City:           ev.City,
			UTMSource:      ev.UTMSource,
			EventName:      ev.EventName,
			CreatedAt:      ev.CreatedAt,
		})
	}
	return page.Total, out, nil
}

func (a *mcpAnalyticsReaderAdapter) GetEventData(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	start, end time.Time,
	filters []mcpdomain.FilterClause,
	eventName, propertyKey string,
	limit int32,
) (mcpdomain.EventDataSnapshot, error) {
	res, err := a.getEventData.Handle(ctx, overviewquery.GetEventDataInput{
		PrincipalID: principalID,
		WebsiteID:   websiteID,
		Start:       start,
		End:         end,
		Filters:     toOverviewFilters(filters),
		EventName:   eventName,
		PropertyKey: propertyKey,
		Limit:       limit,
	})
	if err != nil {
		return mcpdomain.EventDataSnapshot{}, mapMCPError(err)
	}
	props := make([]mcpdomain.EventDataProperty, 0, len(res.Properties))
	for _, p := range res.Properties {
		props = append(props, mcpdomain.EventDataProperty{
			EventName:    p.EventName,
			PropertyKey:  p.PropertyKey,
			Total:        p.Total,
			UniqueValues: p.UniqueValues,
			Visitors:     p.Visitors,
		})
	}
	items := make([]mcpdomain.EventDataValue, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, mcpdomain.EventDataValue{
			EventName:     it.EventName,
			PropertyKey:   it.PropertyKey,
			PropertyValue: it.PropertyValue,
			Total:         it.Total,
			Visitors:      it.Visitors,
		})
	}
	return mcpdomain.EventDataSnapshot{
		TotalEvents: res.TotalEvents,
		Properties:  props,
		Items:       items,
	}, nil
}

func (a *mcpAnalyticsReaderAdapter) ListAnnotations(ctx context.Context, principalID, websiteID uuid.UUID, startDate, endDate time.Time) ([]mcpdomain.AnnotationItem, error) {
	rows, err := a.listSegments.HandleAnnotations(ctx, principalID, websiteID, startDate, endDate)
	if err != nil {
		return nil, mapMCPError(err)
	}
	out := make([]mcpdomain.AnnotationItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpdomain.AnnotationItem{
			ID:        r.ID,
			EventDate: r.EventDate,
			Title:     r.Title,
			Note:      r.Note,
		})
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) ListCampaignLinks(ctx context.Context, principalID, websiteID uuid.UUID, kind string) ([]mcpdomain.CampaignLinkItem, error) {
	rows, err := a.listLinks.HandleListLinks(ctx, principalID, websiteID, kind)
	if err != nil {
		return nil, mapMCPError(err)
	}
	out := make([]mcpdomain.CampaignLinkItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpdomain.CampaignLinkItem{
			ID:        r.ID,
			Kind:      r.Kind,
			Name:      r.Name,
			Slug:      r.Slug,
			TargetURL: r.TargetURL,
			Enabled:   r.Enabled,
			HitCount:  r.HitCount,
			CreatedAt: r.CreatedAt,
			UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) ListCampaignLinkHits(ctx context.Context, principalID, websiteID, linkID uuid.UUID, limit int32) ([]mcpdomain.CampaignLinkHitItem, error) {
	rows, err := a.listLinks.HandleListLinkHits(ctx, principalID, websiteID, linkID, limit)
	if err != nil {
		return nil, mapMCPError(err)
	}
	out := make([]mcpdomain.CampaignLinkHitItem, 0, len(rows))
	for _, r := range rows {
		browser, osName, device := clientinfo.ParseUserAgent(r.UserAgent)
		out = append(out, mcpdomain.CampaignLinkHitItem{
			ReferrerDomain: r.ReferrerDomain,
			Browser:        browser,
			OS:             osName,
			Device:         device,
			CreatedAt:      r.CreatedAt,
		})
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) ListErrorIssues(ctx context.Context, principalID, websiteID uuid.UUID, status string, start, end time.Time, limit int32) ([]mcpdomain.ErrorIssueSnapshot, error) {
	rows, err := a.getExperience.HandleListErrorIssues(ctx, principalID, websiteID, status, start, end, limit)
	if err != nil {
		return nil, mapMCPError(err)
	}
	out := make([]mcpdomain.ErrorIssueSnapshot, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpdomain.ErrorIssueSnapshot{
			ID:               r.ID,
			Name:             r.Name,
			Message:          r.Message,
			NormalizedStack:  r.NormalizedStack,
			Status:           r.Status,
			Occurrences:      r.Occurrences,
			AffectedSessions: r.AffectedSessions,
			FirstSeenAt:      r.FirstSeenAt,
			LastSeenAt:       r.LastSeenAt,
			LastURLPath:      r.LastURLPath,
			LastRelease:      r.LastRelease,
		})
	}
	return out, nil
}

func (a *mcpAnalyticsReaderAdapter) GetVitals(ctx context.Context, principalID, websiteID uuid.UUID, urlPath string, start, end time.Time) (mcpdomain.VitalsSnapshot, error) {
	res, err := a.getExperience.HandleGetVitals(ctx, principalID, websiteID, urlPath, start, end)
	if err != nil {
		return mcpdomain.VitalsSnapshot{}, mapMCPError(err)
	}
	metrics := make([]mcpdomain.VitalMetricSnapshot, 0, len(res.Metrics))
	for _, m := range res.Metrics {
		metrics = append(metrics, mcpdomain.VitalMetricSnapshot{
			MetricName:            m.MetricName,
			Samples:               m.Samples,
			P50:                   m.P50,
			P75:                   m.P75,
			P95:                   m.P95,
			GoodCount:             m.GoodCount,
			NeedsImprovementCount: m.NeedsImprovementCount,
			PoorCount:             m.PoorCount,
			GoodRate:              m.GoodRate,
			P75Rating:             m.P75Rating,
		})
	}
	paths := make([]mcpdomain.VitalPathSnapshot, 0, len(res.Paths))
	for _, p := range res.Paths {
		paths = append(paths, mcpdomain.VitalPathSnapshot{
			URLPath:  p.URLPath,
			Samples:  p.Samples,
			LCPP75:   p.LCPP75,
			INPP75:   p.INPP75,
			CLSP75:   p.CLSP75,
			FCPP75:   p.FCPP75,
			TTFBP75:  p.TTFBP75,
			PoorRate: p.PoorRate,
		})
	}
	return mcpdomain.VitalsSnapshot{
		URLPath:      res.URLPath,
		TotalSamples: res.TotalSamples,
		Metrics:      metrics,
		Paths:        paths,
	}, nil
}

func (a *mcpAnalyticsReaderAdapter) RunConversion(ctx context.Context, params mcpdomain.ConversionQueryParams) (mcpdomain.ConversionResult, error) {
	var raw any
	var err error
	switch params.Mode {
	case "goals":
		goals := make([]reportdomain.GoalSpec, 0, len(params.Steps))
		for _, st := range params.Steps {
			goals = append(goals, reportdomain.GoalSpec{
				Name:  st.Name,
				Type:  reportdomain.StepType(st.Type),
				Value: st.Value,
			})
		}
		raw, err = a.runGoals.Handle(ctx, reportquery.RunGoalsInput{
			PrincipalID: params.PrincipalID,
			WebsiteID:   params.WebsiteID,
			Start:       params.Start,
			End:         params.End,
			Goals:       goals,
		})
	case "funnel":
		steps := make([]reportdomain.FunnelStep, 0, len(params.Steps))
		for _, st := range params.Steps {
			steps = append(steps, reportdomain.FunnelStep{
				Type:  reportdomain.StepType(st.Type),
				Value: st.Value,
			})
		}
		raw, err = a.runFunnel.Handle(ctx, reportquery.RunFunnelInput{
			PrincipalID:   params.PrincipalID,
			WebsiteID:     params.WebsiteID,
			Start:         params.Start,
			End:           params.End,
			WindowMinutes: params.WindowMinutes,
			Steps:         steps,
		})
	case "attribution":
		raw, err = a.runAttribution.Handle(ctx, reportquery.RunAttributionInput{
			PrincipalID:  params.PrincipalID,
			WebsiteID:    params.WebsiteID,
			Start:        params.Start,
			End:          params.End,
			Model:        reportdomain.AttributionModel(params.Model),
			Channel:      reportdomain.AttributionChannel(params.Channel),
			GoalType:     reportdomain.StepType(params.GoalType),
			GoalValue:    params.GoalValue,
			LookbackDays: params.LookbackDays,
		})
	case "retention":
		raw, err = a.runRetention.Handle(ctx, reportquery.RunRetentionInput{
			PrincipalID:    params.PrincipalID,
			WebsiteID:      params.WebsiteID,
			ViewerTimezone: params.ViewerTimezone,
			Start:          params.Start,
			End:            params.End,
			MaxDays:        params.MaxDays,
		})
	case "journey":
		raw, err = a.runJourney.Handle(ctx, reportquery.RunJourneyInput{
			PrincipalID: params.PrincipalID,
			WebsiteID:   params.WebsiteID,
			Start:       params.Start,
			End:         params.End,
			Steps:       params.JourneySteps,
			StartPath:   params.StartPath,
			EndPath:     params.EndPath,
			Limit:       params.Limit,
		})
	default:
		return mcpdomain.ConversionResult{}, fmt.Errorf("%w: unsupported conversion mode %q", mcpdomain.ErrInvalidArgument, params.Mode)
	}
	if err != nil {
		return mcpdomain.ConversionResult{}, mapMCPError(err)
	}
	encoded, mErr := json.Marshal(raw)
	if mErr != nil {
		return mcpdomain.ConversionResult{}, mErr
	}
	return mcpdomain.ConversionResult{
		Mode:    params.Mode,
		Payload: encoded,
	}, nil
}
