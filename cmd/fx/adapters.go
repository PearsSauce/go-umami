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
	usercmd "umami-go/internal/iam/user/application/command"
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

// NewWebsiteTimezoneAdapter 将 workspace.website 绑定至 analytics.rollup 时区与生命周期窄口。
func NewWebsiteTimezoneAdapter(sites websitedomain.Repository) rollupdomain.WebsiteTimezoneReader {
	return &websiteTimezoneAdapter{sites: sites}
}

func (a *websiteTimezoneAdapter) GetWebsiteRollupMeta(ctx context.Context, websiteID uuid.UUID) (rollupdomain.WebsiteRollupMeta, error) {
	lc, err := a.sites.FindLifecycleByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return rollupdomain.WebsiteRollupMeta{Active: false}, nil
		}
		return rollupdomain.WebsiteRollupMeta{}, err
	}
	return rollupdomain.WebsiteRollupMeta{
		ReportTimezone: lc.ReportTimezone,
		Active:         lc.IsActive(),
		ResetAt:        lc.ResetAt,
	}, nil
}

type websiteLifecycleAdapter struct {
	sites websitedomain.Repository
}

// NewWebsiteLifecycleAdapter 将 workspace.website 生命周期状态绑定至 ingest.event 批刷过滤窄口。
func NewWebsiteLifecycleAdapter(sites websitedomain.Repository) eventdomain.WebsiteLifecycleReader {
	return &websiteLifecycleAdapter{sites: sites}
}

func (a *websiteLifecycleAdapter) ListLifecyclesByIDs(ctx context.Context, websiteIDs []uuid.UUID) (map[uuid.UUID]eventdomain.WebsiteLifecycleState, error) {
	rows, err := a.sites.ListLifecyclesByIDs(ctx, websiteIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]eventdomain.WebsiteLifecycleState, len(rows))
	for id, lc := range rows {
		out[id] = eventdomain.WebsiteLifecycleState{
			Active:  lc.IsActive(),
			ResetAt: lc.ResetAt,
		}
	}
	return out, nil
}

type websiteAccessAdapter struct {
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewWebsiteAccessAdapter 将 workspace.website 统一鉴权服务绑定至 analytics.overview 多租户鉴权窄口。
func NewWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) overviewdomain.WebsiteAccessReader {
	return &websiteAccessAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *websiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (overviewdomain.WebsiteScope, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectReadAllowed)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return overviewdomain.WebsiteScope{}, overviewdomain.ErrWebsiteNotFound
		}
		return overviewdomain.WebsiteScope{}, err
	}
	if grant.Level == websitequery.WebsiteAccessNone {
		return overviewdomain.WebsiteScope{}, overviewdomain.ErrWebsiteForbidden
	}
	return overviewdomain.WebsiteScope{
		WebsiteID:      grant.Website.ID,
		ReportTimezone: grant.Website.ReportTimezone,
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
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewReportWebsiteAccessAdapter 将 workspace.website 统一鉴权服务绑定至 analytics.report 多租户鉴权窄口。
func NewReportWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) reportdomain.WebsiteAccessReader {
	return &reportWebsiteAccessAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *reportWebsiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (reportdomain.WebsiteScope, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectReadAllowed)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return reportdomain.WebsiteScope{}, reportdomain.ErrWebsiteNotFound
		}
		return reportdomain.WebsiteScope{}, err
	}
	if grant.Level == websitequery.WebsiteAccessNone {
		return reportdomain.WebsiteScope{}, reportdomain.ErrWebsiteForbidden
	}
	return reportdomain.WebsiteScope{
		WebsiteID:      grant.Website.ID,
		ReportTimezone: grant.Website.ReportTimezone,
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
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewSegmentWebsitePermissionAdapter 将 workspace.website 统一鉴权服务绑定至 workspace.segment 多租户权限窄口。
func NewSegmentWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) segmentdomain.WebsitePermissionReader {
	return &segmentWebsitePermissionAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *segmentWebsitePermissionAdapter) CheckWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (segmentdomain.AccessLevel, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectReadAllowed)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return segmentdomain.AccessNone, nil
		}
		return segmentdomain.AccessNone, err
	}
	switch grant.Level {
	case websitequery.WebsiteAccessWrite:
		return segmentdomain.AccessWrite, nil
	case websitequery.WebsiteAccessRead:
		return segmentdomain.AccessRead, nil
	default:
		return segmentdomain.AccessNone, nil
	}
}

type linkWebsitePermissionAdapter struct {
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewLinkWebsitePermissionAdapter 将 workspace.website 统一鉴权服务绑定至 workspace.link 站点读写权限窄口。
func NewLinkWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) linkdomain.WebsitePermissionReader {
	return &linkWebsitePermissionAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *linkWebsitePermissionAdapter) ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (linkdomain.AccessLevel, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectReadAllowed)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return linkdomain.AccessNone, linkdomain.ErrWebsiteNotFound
		}
		return linkdomain.AccessNone, err
	}
	switch grant.Level {
	case websitequery.WebsiteAccessWrite:
		return linkdomain.AccessWrite, nil
	case websitequery.WebsiteAccessRead:
		return linkdomain.AccessRead, nil
	default:
		return linkdomain.AccessNone, nil
	}
}

type boardWebsitePermissionAdapter struct {
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewBoardWebsitePermissionAdapter 将 workspace.website 统一鉴权服务绑定至 workspace.board 站点读写权限窄口。
func NewBoardWebsitePermissionAdapter(sites websitedomain.Repository, teams teamdomain.Repository) boarddomain.WebsitePermissionReader {
	return &boardWebsitePermissionAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *boardWebsitePermissionAdapter) ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (boarddomain.AccessLevel, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectInteractiveOnly)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return boarddomain.AccessNone, boarddomain.ErrWebsiteNotFound
		}
		return boarddomain.AccessNone, err
	}
	switch grant.Level {
	case websitequery.WebsiteAccessWrite:
		return boarddomain.AccessWrite, nil
	case websitequery.WebsiteAccessRead:
		return boarddomain.AccessRead, nil
	default:
		return boarddomain.AccessNone, nil
	}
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
	sites    websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

// NewExperienceWebsiteAccessAdapter 将 workspace.website 统一鉴权服务绑定至 analytics.experience 多租户鉴权窄口。
func NewExperienceWebsiteAccessAdapter(sites websitedomain.Repository, teams teamdomain.Repository) expdomain.WebsiteAccessReader {
	return &experienceWebsiteAccessAdapter{sites: sites, teamPerm: NewWebsiteTeamPermissionAdapter(teams)}
}

func (a *experienceWebsiteAccessAdapter) AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	return a.authorize(ctx, principalID, websiteID, false)
}

func (a *experienceWebsiteAccessAdapter) AuthorizeWebsiteWrite(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	return a.authorize(ctx, principalID, websiteID, true)
}

func (a *experienceWebsiteAccessAdapter) authorize(ctx context.Context, principalID, websiteID uuid.UUID, requireWrite bool) (expdomain.WebsiteScope, error) {
	grant, err := websitequery.AuthorizeWebsiteAccess(ctx, a.sites, a.teamPerm, principalID, websiteID, websitequery.AdminInspectReadAllowed)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return expdomain.WebsiteScope{}, expdomain.ErrWebsiteNotFound
		}
		return expdomain.WebsiteScope{}, err
	}
	if grant.Level == websitequery.WebsiteAccessNone || (requireWrite && grant.Level != websitequery.WebsiteAccessWrite) {
		return expdomain.WebsiteScope{}, expdomain.ErrWebsiteForbidden
	}
	return expdomain.WebsiteScope{
		WebsiteID:      grant.Website.ID,
		ReportTimezone: grant.Website.ReportTimezone,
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
	uc *usercmd.ProvisionOIDCUser
}

// NewOIDCUserProvisionerAdapter 将 iam.user 的 OIDC 建号用例绑定至 iam.authn 窄口。
func NewOIDCUserProvisionerAdapter(users userdomain.Repository) authndomain.OIDCUserProvisioner {
	return &oidcUserProvisionerAdapter{uc: usercmd.NewProvisionOIDCUser(users)}
}

func (a *oidcUserProvisionerAdapter) ResolveOrProvisionOIDCUser(
	ctx context.Context,
	profile authndomain.OIDCExternalProfile,
	policy authndomain.OIDCProvisionPolicy,
	now time.Time,
) (authndomain.OIDCProvisionResult, error) {
	res, err := a.uc.HandleTx(ctx, usercmd.OIDCExternalProfile{
		Provider:          profile.Provider,
		Issuer:            profile.Issuer,
		Subject:           profile.Subject,
		PreferredUsername: profile.PreferredUsername,
		DisplayName:       profile.DisplayName,
		Email:             profile.Email,
		EmailVerified:     profile.EmailVerified,
		AvatarURL:         profile.AvatarURL,
	}, usercmd.OIDCProvisionPolicy{
		AllowAutoProvision: policy.AllowAutoProvision,
		DefaultRole:        policy.DefaultRole,
		PromoteToAdmin:     policy.PromoteToAdmin,
	}, now)
	if err != nil {
		if errors.Is(err, usercmd.ErrOIDCAutoProvisionOff) {
			return authndomain.OIDCProvisionResult{}, authndomain.ErrOIDCAutoProvisionOff
		}
		if errors.Is(err, usercmd.ErrOIDCIdentityConflict) {
			return authndomain.OIDCProvisionResult{}, authndomain.ErrOIDCIdentityConflict
		}
		return authndomain.OIDCProvisionResult{}, err
	}
	return authndomain.OIDCProvisionResult{
		UserID:   res.UserID,
		Username: res.Username,
		Role:     res.Role,
		Disabled: res.Disabled,
	}, nil
}

func (a *oidcUserProvisionerAdapter) LinkOIDCIdentity(
	ctx context.Context,
	userID uuid.UUID,
	profile authndomain.OIDCExternalProfile,
	now time.Time,
) error {
	err := a.uc.LinkIdentityTx(ctx, userID, usercmd.OIDCExternalProfile{
		Provider:          profile.Provider,
		Issuer:            profile.Issuer,
		Subject:           profile.Subject,
		PreferredUsername: profile.PreferredUsername,
		DisplayName:       profile.DisplayName,
		Email:             profile.Email,
		EmailVerified:     profile.EmailVerified,
		AvatarURL:         profile.AvatarURL,
	}, now)
	if errors.Is(err, usercmd.ErrOIDCIdentityConflict) {
		return authndomain.ErrOIDCIdentityConflict
	}
	return err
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

type rollupRetentionPortAdapter struct {
	rollups rollupdomain.RollupPurger
}

func (a *rollupRetentionPortAdapter) FirstPendingDailyEvent(ctx context.Context) (*time.Time, error) {
	return a.rollups.FirstPendingDailyEvent(ctx)
}

func (a *rollupRetentionPortAdapter) BackfillDailyStep(ctx context.Context, now time.Time) (bool, bool, error) {
	return a.rollups.BackfillDailyStep(ctx, now)
}

func (a *rollupRetentionPortAdapter) PurgeExpiredDimHourlyBatch(ctx context.Context, dimCutoff time.Time, batchLimit int32) (int64, error) {
	return a.rollups.PurgeExpiredDimHourlyBatch(ctx, dimCutoff, batchLimit)
}

func (a *rollupRetentionPortAdapter) PurgeExpiredVisitSummaryBatch(ctx context.Context, detailCutoff time.Time, batchLimit int32) (int64, error) {
	return a.rollups.PurgeExpiredVisitSummaryBatch(ctx, detailCutoff, batchLimit)
}

func (a *rollupRetentionPortAdapter) PurgeExpiredUTCHourly(ctx context.Context, hourlyCutoff time.Time) (int64, error) {
	return a.rollups.PurgeExpiredUTCHourly(ctx, hourlyCutoff)
}

func (a *rollupRetentionPortAdapter) ListWebsitesWithExpiredSiteTZDaily(ctx context.Context, safeSummaryLocalDay time.Time) ([]uuid.UUID, error) {
	return a.rollups.ListWebsitesWithExpiredSiteTZDaily(ctx, safeSummaryLocalDay)
}

func (a *rollupRetentionPortAdapter) FoldExpiredSiteTZDailyForSite(ctx context.Context, websiteID uuid.UUID, safeSummaryLocalDay time.Time, now time.Time) (int64, error) {
	return a.rollups.FoldExpiredSiteTZDailyForSite(ctx, websiteID, safeSummaryLocalDay, now)
}

func (a *rollupRetentionPortAdapter) PreviewRollupRetention(
	ctx context.Context,
	dimCutoff, detailCutoff time.Time,
	hourlyCutoff, safeSummaryLocalDay *time.Time,
) (settingsdomain.RetentionRollupPreview, error) {
	rc, err := a.rollups.PreviewRollupRetention(ctx, dimCutoff, detailCutoff, hourlyCutoff, safeSummaryLocalDay)
	if err != nil {
		return settingsdomain.RetentionRollupPreview{}, err
	}
	return settingsdomain.RetentionRollupPreview{
		DimRowsToDelete:    rc.DimRowsToDelete,
		VisitRowsToDelete:  rc.VisitRowsToDelete,
		HourlyRowsToDelete: rc.HourlyRowsToDelete,
		DailyRowsToFold:    rc.DailyRowsToFold,
		DailyRowsPreserved: rc.DailyRowsPreserved,
		ArchiveSitesCount:  rc.ArchiveSitesCount,
	}, nil
}

func (a *rollupRetentionPortAdapter) ListDailyRowsMissingVisitStats(ctx context.Context, maxLocalDay time.Time, limit int32) ([]settingsdomain.RetentionMissingDailyRow, error) {
	rows, err := a.rollups.ListDailyRowsMissingVisitStats(ctx, maxLocalDay, limit)
	if err != nil {
		return nil, err
	}
	out := make([]settingsdomain.RetentionMissingDailyRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, settingsdomain.RetentionMissingDailyRow{
			WebsiteID:      r.WebsiteID,
			ReportTimezone: r.ReportTimezone,
			LocalDay:       r.LocalDay,
		})
	}
	return out, nil
}

func (a *rollupRetentionPortAdapter) GetEarliestPendingBackfillDay(ctx context.Context, maxLocalDay time.Time) (*time.Time, error) {
	return a.rollups.GetEarliestPendingBackfillDay(ctx, maxLocalDay)
}

func (a *rollupRetentionPortAdapter) ApplyDailyVisitStatsBackfill(ctx context.Context, websiteID uuid.UUID, localDay time.Time, visits, bounces, durationSec int64, now time.Time) (int64, error) {
	return a.rollups.ApplyDailyVisitStatsBackfill(ctx, websiteID, localDay, visits, bounces, durationSec, now)
}

func (a *rollupRetentionPortAdapter) MarkDailyVisitStatsBackfilled(ctx context.Context, websiteID uuid.UUID, localDay time.Time, now time.Time) (int64, error) {
	return a.rollups.MarkDailyVisitStatsBackfilled(ctx, websiteID, localDay, now)
}

func (a *rollupRetentionPortAdapter) AdvanceDimCompleteSince(ctx context.Context, cutoffHour, now time.Time) error {
	return a.rollups.AdvanceDimCompleteSince(ctx, cutoffHour, now)
}

func (a *rollupRetentionPortAdapter) AdvanceHourlyCompleteSince(ctx context.Context, cutoffHour, now time.Time) error {
	return a.rollups.AdvanceHourlyCompleteSince(ctx, cutoffHour, now)
}

// NewRetentionPurgerAdapter 将各数据拥有座的清理窄口绑定至 platform.settings 留存 GC 应用用例。
func NewRetentionPurgerAdapter(
	txMgr database.TransactionManager,
	events eventdomain.EventPurger,
	tele teledomain.TelemetryPurger,
	vitals vitalsdomain.VitalsPurger,
	rollups rollupdomain.RollupPurger,
) settingsdomain.RetentionPurger {
	return settingscmd.NewRetentionGCService(
		txMgr,
		events,
		tele,
		vitals,
		&rollupRetentionPortAdapter{rollups: rollups},
	)
}

// NewProductionRetentionPurgerAdapter 在生产组合根中为留存 GC 绑定跨副本分布式 advisory lock
// 及认证会话/审计、短链/像素明细与 Step-Up 票据冷表清理窄口。
func NewProductionRetentionPurgerAdapter(
	txMgr database.TransactionManager,
	locker database.AdvisoryLocker,
	events eventdomain.EventPurger,
	tele teledomain.TelemetryPurger,
	vitals vitalsdomain.VitalsPurger,
	rollups rollupdomain.RollupPurger,
	authn authndomain.AuthnPurger,
	linkHits linkdomain.LinkHitPurger,
	security secdomain.SecurityPurger,
) settingsdomain.RetentionPurger {
	return settingscmd.NewRetentionGCService(
		txMgr,
		events,
		tele,
		vitals,
		&rollupRetentionPortAdapter{rollups: rollups},
	).WithLocker(locker).WithAuxiliaryPurgers(authn, linkHits).WithSecurityPurger(security)
}

// WithRetentionBackfillLimit 允许集成测试覆盖单轮回填日行上限，以验证回填未完成时的删除水位闸门。
func WithRetentionBackfillLimit(p settingsdomain.RetentionPurger, limit int32) {
	if svc, ok := p.(*settingscmd.RetentionGCService); ok && limit > 0 {
		svc.WithBackfillLimit(limit)
	}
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
