package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	apikeycmd "umami-go/internal/iam/apikey/application/command"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeydomain "umami-go/internal/iam/apikey/domain"
	apikeyrepo "umami-go/internal/iam/apikey/infrastructure/repository"
	apikeyhttp "umami-go/internal/iam/apikey/interfaces/http"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamcmd "umami-go/internal/iam/team/application/command"
	teamquery "umami-go/internal/iam/team/application/query"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	teamhttp "umami-go/internal/iam/team/interfaces/http"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	segmentcmd "umami-go/internal/workspace/segment/application/command"
	segmentquery "umami-go/internal/workspace/segment/application/query"
	segmentdomain "umami-go/internal/workspace/segment/domain"
	segmentrepo "umami-go/internal/workspace/segment/infrastructure/repository"
	segmenthttp "umami-go/internal/workspace/segment/interfaces/http"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase2APIKeyAndSegmentAnnotationEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 apikey/segment test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 apikey/segment test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p2_keyseg_%d", time.Now().UnixNano()%1_000_000)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	}()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, execErr := conn.Exec(ctx, "SET search_path TO "+schema)
		return execErr
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if _, err := database.RunEmbeddedMigrations(ctx, pool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatalf("embedded migrations failed: %v", err)
	}

	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	kRepo := apikeyrepo.NewAPIKeyRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	segRepo := segmentrepo.NewSegmentRepo()
	oRepo := overviewrepo.NewOverviewRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("keyseg-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	keyVerifier := apikeyquery.NewVerifyAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo))
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, keyVerifier)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	apikeyhttp.NewHandler(
		apikeycmd.NewCreateAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo)),
		apikeycmd.NewRevokeAPIKey(txMgr, kRepo),
		apikeyquery.NewListAPIKeys(txMgr, kRepo),
		authMW,
	).RegisterRoutes(e)

	userDir := fxapp.NewTeamUserDirectoryAdapter(uRepo)
	teamhttp.NewHandler(
		teamcmd.NewCreateTeam(txMgr, tRepo),
		teamcmd.NewJoinTeam(txMgr, tRepo),
		teamcmd.NewManageMembers(txMgr, tRepo, userDir),
		teamcmd.NewRotateAccessCode(txMgr, tRepo),
		teamquery.NewListMyTeams(txMgr, tRepo),
		teamquery.NewListTeamMembers(txMgr, tRepo, userDir),
		authMW,
	).RegisterRoutes(e)

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	websitehttp.NewHandler(
		websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm),
		websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm),
		websitequery.NewListWebsites(txMgr, wRepo, teamPerm),
		authMW,
	).RegisterRoutes(e)

	segAccess := fxapp.NewSegmentWebsitePermissionAdapter(wRepo, tRepo)
	segmenthttp.NewHandler(
		segmentcmd.NewManageSegments(txMgr, segAccess, segRepo),
		segmentquery.NewListSegments(txMgr, segAccess, segRepo),
		authMW,
	).RegisterRoutes(e)

	ovAccess := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	overviewhttp.NewHandler(
		overviewquery.NewGetOverview(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewGetActive(txMgr, ovAccess, oRepo),
		overviewquery.NewGetMetrics(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewListSessions(txMgr, ovAccess, oRepo),
		overviewquery.NewListEvents(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewGetSharedOverview(txMgr, txMgr, fxapp.NewShareSiteAccessAdapter(wRepo), oRepo),
		authMW,
	).RegisterRoutes(e)

	// 1. 建立 owner、team-view-only 成员与 outsider，并创建团队归属站点。
	passHash, err := hasher.Hash("KeySegPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerID, viewerID, outsiderID := uuid.New(), uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: ownerID, Username: "ks_owner", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: viewerID, Username: "ks_viewer", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
			{ID: outsiderID, Username: "ks_outsider", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	teamView, err := teamcmd.NewCreateTeam(txMgr, tRepo).Handle(ctx, teamcmd.CreateTeamInput{ActorID: ownerID, Name: "Ops Team"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := teamcmd.NewManageMembers(txMgr, tRepo, userDir).AddByUsername(ctx, teamcmd.AddMemberInput{
		ActorID: ownerID, TeamID: teamView.ID, Username: "ks_viewer", Role: string(teamdomain.RoleViewOnly),
	}); err != nil {
		t.Fatal(err)
	}
	site, err := websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm).Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerID, TeamID: &teamView.ID, Name: "KeySeg Site", Domain: "ks.example.com", ReportTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}

	ownerTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ks_owner", Password: "KeySegPass2026!"})
	viewerTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ks_viewer", Password: "KeySegPass2026!"})
	outsiderTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ks_outsider", Password: "KeySegPass2026!"})

	// 2. owner 签发只读开放 API Key（analytics:read + websites:read），校验一次性明文与列表零摘要泄露。
	issueRec := doJSON(e, http.MethodPost, "/v1/iam/apikey/me",
		`{"name":"BI ReadOnly","scopes":["analytics:read","websites:read"],"expires_in_days":30}`, ownerTok.AccessToken)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue api key failed: %d %s", issueRec.Code, issueRec.Body.String())
	}
	var issued apikeydomain.IssuedAPIKey
	if err := json.Unmarshal(issueRec.Body.Bytes(), &issued); err != nil || !strings.HasPrefix(issued.RawKey, "umk_") || issued.Key.ID.Version() != 7 {
		t.Fatalf("unexpected issued key: %+v err=%v", issued, err)
	}
	listKeysRec := doJSON(e, http.MethodGet, "/v1/iam/apikey/me", "", ownerTok.AccessToken)
	if listKeysRec.Code != http.StatusOK || strings.Contains(listKeysRec.Body.String(), issued.RawKey) {
		t.Fatalf("api key list must not leak raw key: code=%d body=%s", listKeysRec.Code, listKeysRec.Body.String())
	}

	// 3. 验证 Bearer umk_* 作用域守卫：
	// - 允许 websites:read 与 analytics:read
	// - 拒绝缺少 websites:write 的写操作（403）
	// - 拒绝 API Key 反向管理 API Key 或修改团队（403）
	if rec := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", issued.RawKey); rec.Code != http.StatusOK {
		t.Fatalf("api key websites:read expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/stats?tz=Asia/Shanghai", site.ID), "", issued.RawKey); rec.Code != http.StatusOK {
		t.Fatalf("api key analytics:read expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", site.ID),
		`{"kind":"segment","name":"Blocked","parameters":{"filters":[{"column":"url_path","op":"eq","value":"/"}]}}`, issued.RawKey); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only api key write expected 403, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, "/v1/iam/apikey/me", `{"name":"Backdoor","scopes":["analytics:read"]}`, issued.RawKey); rec.Code != http.StatusForbidden {
		t.Fatalf("api key minting new api key expected 403, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, "/v1/iam/team/me", `{"name":"Sneaky"}`, issued.RawKey); rec.Code != http.StatusForbidden {
		t.Fatalf("api key creating team expected 403, got %d", rec.Code)
	}

	// 4. 吊销 API Key 后下一次请求立即返回 401（零存活缓存）。
	revokeRec := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/iam/apikey/me/%s", issued.Key.ID), "", ownerTok.AccessToken)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke api key failed: %d %s", revokeRec.Code, revokeRec.Body.String())
	}
	if rec := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", issued.RawKey); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked api key must immediately return 401, got %d", rec.Code)
	}

	// 5. 分段、Cohort 与时间线标注 CRUD + 白名单拦截 + 多租户团队 RBAC。
	if rec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", site.ID),
		`{"kind":"segment","name":"Unsafe","parameters":{"filters":[{"column":"password_hash","op":"eq","value":"x"}]}}`, ownerTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsafe column segment expected 400, got %d", rec.Code)
	}

	segRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", site.ID),
		`{"kind":"segment","name":"Pricing Traffic","parameters":{"filters":[{"column":"url_path","op":"eq","value":"/pricing"}],"date_range_days":30}}`, ownerTok.AccessToken)
	if segRec.Code != http.StatusOK {
		t.Fatalf("create segment failed: %d %s", segRec.Code, segRec.Body.String())
	}
	var createdSeg segmentdomain.Segment
	if err := json.Unmarshal(segRec.Body.Bytes(), &createdSeg); err != nil {
		t.Fatal(err)
	}
	if createdSeg.ID.Version() != 7 {
		t.Fatalf("expected segment ID to be UUID v7, got v%d (%s)", createdSeg.ID.Version(), createdSeg.ID)
	}

	cohortRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", site.ID),
		`{"kind":"cohort","name":"Launch Cohort","parameters":{"filters":[{"column":"utm_source","op":"eq","value":"github"}]}}`, ownerTok.AccessToken)
	if cohortRec.Code != http.StatusOK {
		t.Fatalf("create cohort failed: %d %s", cohortRec.Code, cohortRec.Body.String())
	}

	annRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/annotations", site.ID),
		`{"event_date":"2026-03-08","title":"v2.0 Launch","note":"Single binary live"}`, ownerTok.AccessToken)
	if annRec.Code != http.StatusOK {
		t.Fatalf("create annotation failed: %d %s", annRec.Code, annRec.Body.String())
	}
	var createdAnn segmentdomain.Annotation
	if err := json.Unmarshal(annRec.Body.Bytes(), &createdAnn); err != nil {
		t.Fatal(err)
	}
	if createdAnn.ID.Version() != 7 {
		t.Fatalf("expected annotation ID to be UUID v7, got v%d (%s)", createdAnn.ID.Version(), createdAnn.ID)
	}

	// viewer (team-view-only) 可读分段与标注，但写操作必须返回 403；outsider 读写一律 403。
	viewerSegs := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/workspace/segment/me/%s/segments?kind=cohort", site.ID), "", viewerTok.AccessToken)
	if viewerSegs.Code != http.StatusOK || !strings.Contains(viewerSegs.Body.String(), "Launch Cohort") {
		t.Fatalf("viewer list cohorts failed: %d %s", viewerSegs.Code, viewerSegs.Body.String())
	}
	viewerAnns := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/workspace/segment/me/%s/annotations?start_date=2026-03-01&end_date=2026-03-31", site.ID), "", viewerTok.AccessToken)
	if viewerAnns.Code != http.StatusOK || !strings.Contains(viewerAnns.Body.String(), "v2.0 Launch") {
		t.Fatalf("viewer list annotations failed: %d %s", viewerAnns.Code, viewerAnns.Body.String())
	}
	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/workspace/segment/me/%s/segments/%s", site.ID, createdSeg.ID), "", viewerTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer delete segment expected 403, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", site.ID), "", outsiderTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("outsider list segments expected 403, got %d", rec.Code)
	}

	// owner 删除分段与标注成功。
	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/workspace/segment/me/%s/segments/%s", site.ID, createdSeg.ID), "", ownerTok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("owner delete segment failed: %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/workspace/segment/me/%s/annotations/%s", site.ID, createdAnn.ID), "", ownerTok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("owner delete annotation failed: %d", rec.Code)
	}
}
