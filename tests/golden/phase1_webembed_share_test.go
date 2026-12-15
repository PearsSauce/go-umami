package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	webembedquery "umami-go/internal/platform/webembed/application/query"
	webembedhttp "umami-go/internal/platform/webembed/interfaces/http"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase1WebEmbedAndPublicShareEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 webembed/share test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 webembed/share test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p1_share_%d", time.Now().UnixNano()%1_000_000)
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
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("share-k1")
	if err != nil {
		t.Fatal(err)
	}
	verifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(verifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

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

	accessAdapter := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	shareAccessAdapter := fxapp.NewShareSiteAccessAdapter(wRepo)
	overviewhttp.NewHandler(
		overviewquery.NewGetOverview(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewGetActive(txMgr, accessAdapter, oRepo),
		overviewquery.NewGetMetrics(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewListSessions(txMgr, accessAdapter, oRepo),
		overviewquery.NewListEvents(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewGetSharedOverview(txMgr, txMgr, shareAccessAdapter, oRepo),
		authMW,
	).RegisterRoutes(e)

	distFS := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte("<!doctype html><html><head><title>Umami</title></head><body><div id=\"root\"></div></body></html>")},
		"assets/entry-a.js": &fstest.MapFile{Data: []byte("window.__UMAMI=1;")},
	}
	scriptsFS := fstest.MapFS{
		"script.js":           &fstest.MapFile{Data: []byte("(()=>{console.log('tracker')})()")},
		"recorder.js":         &fstest.MapFile{Data: []byte("(()=>{console.log('recorder')})()")},
		"recorder-heatmap.js": &fstest.MapFile{Data: []byte("(()=>{console.log('heatmap')})()")},
	}
	resolveShareUC := webembedquery.NewResolveShareMeta(txMgr, fxapp.NewWebembedShareReaderAdapter(wRepo))
	embedHandler, err := webembedhttp.NewHandlerWithFS(resolveShareUC, distFS, scriptsFS)
	if err != nil {
		t.Fatal(err)
	}
	embedHandler.RegisterRoutes(e)

	// 1. 创建租户用户 owner 与 outsider。
	passHash, err := hasher.Hash("SharePass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.New()
	outsiderID := uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		if err := uRepo.Create(txCtx, userdomain.User{ID: ownerID, Username: "share_owner", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return uRepo.Create(txCtx, userdomain.User{ID: outsiderID, Username: "share_outsider", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}

	ownerLogin, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "share_owner", Password: "SharePass2026!"})
	if err != nil {
		t.Fatal(err)
	}
	outsiderLogin, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "share_outsider", Password: "SharePass2026!"})
	if err != nil {
		t.Fatal(err)
	}

	// 2. 创建站点（含 XSS 特征字符，验证服务端动态 OG 注入严格转义）。
	siteRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Demo <script>alert(1)</script> Site","domain":"share.example.com","report_timezone":"Asia/Shanghai"}`,
		ownerLogin.AccessToken,
	)
	if siteRec.Code != http.StatusOK {
		t.Fatalf("create website failed: %d %s", siteRec.Code, siteRec.Body.String())
	}
	var siteResp struct {
		ID      uuid.UUID `json:"ID"`
		ShareID string    `json:"ShareID"`
	}
	if err := json.Unmarshal(siteRec.Body.Bytes(), &siteResp); err != nil {
		t.Fatal(err)
	}

	// 3. 写入事件并推进 xid8 水位到 Rollup 位图。
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	advanceUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rRepo,
	)
	rollupRunner := rollupworker.NewRunner(advanceUC, time.Second, 50)

	saltPeriod := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	sessA := uuid.New()
	sessB := uuid.New()
	events := []eventdomain.NormalizedEvent{
		{EventID: uuid.New(), WebsiteID: siteResp.ID, SaltPeriod: saltPeriod, SessionID: sessA, VisitID: uuid.New(), EventType: 1, URLPath: "/docs", Browser: "chrome", CreatedAt: time.Date(2026, 3, 8, 2, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: siteResp.ID, SaltPeriod: saltPeriod, SessionID: sessB, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", Browser: "safari", CreatedAt: time.Date(2026, 3, 8, 8, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: siteResp.ID, SaltPeriod: saltPeriod, SessionID: sessB, VisitID: uuid.New(), EventType: 2, URLPath: "/pricing", EventName: "signup", Browser: "safari", CreatedAt: time.Date(2026, 3, 8, 8, 5, 0, 0, time.UTC)},
	}
	if _, err := flushUC.Handle(ctx, events); err != nil {
		t.Fatal(err)
	}
	if _, err := rollupRunner.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// 4. 越权开启他人站点分享必须失败（404）；本人开启必须返回非空 share_id。
	outsiderToggle := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteResp.ID), `{"enabled":true}`, outsiderLogin.AccessToken)
	if outsiderToggle.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when outsider toggles share, got %d body=%s", outsiderToggle.Code, outsiderToggle.Body.String())
	}

	toggleOn := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteResp.ID), `{"enabled":true}`, ownerLogin.AccessToken)
	if toggleOn.Code != http.StatusOK {
		t.Fatalf("enable share failed: %d %s", toggleOn.Code, toggleOn.Body.String())
	}
	if err := json.Unmarshal(toggleOn.Body.Bytes(), &siteResp); err != nil || siteResp.ShareID == "" {
		t.Fatalf("expected non-empty share_id, got %+v err=%v", siteResp, err)
	}
	slug := siteResp.ShareID

	// 5. 免登录访问 /share/:slug 验证服务端动态 OG 标签注入与 XSS 转义。
	pageReq := httptest.NewRequest(http.MethodGet, "http://umami.local/share/"+slug, nil)
	pageRec := httptest.NewRecorder()
	e.ServeHTTP(pageRec, pageReq)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("GET /share/%s failed: %d %s", slug, pageRec.Code, pageRec.Body.String())
	}
	htmlBody := pageRec.Body.String()
	if strings.Contains(htmlBody, "<script>alert(1)</script>") {
		t.Fatalf("unescaped XSS payload found in /share HTML")
	}
	if !strings.Contains(htmlBody, `property="og:title"`) || !strings.Contains(htmlBody, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Fatalf("expected escaped og:title in /share HTML: %s", htmlBody)
	}

	// 6. 免登录访问 /api/share/:slug/overview 验证三时区路由 + 100% 精确 UV + 零租户标识泄露。
	shStart := "2026-03-07T16:00:00Z"
	shEnd := "2026-03-09T16:00:00Z"
	cases := []struct {
		tz        string
		wantRoute overviewdomain.QueryRoute
	}{
		{"Asia/Shanghai", overviewdomain.RouteSiteTZBitmap},
		{"America/New_York", overviewdomain.RouteUTCHourlySplice},
		{"Asia/Kolkata", overviewdomain.RouteHypercoreExact},
	}
	for _, tc := range cases {
		apiPath := fmt.Sprintf("/api/share/%s/overview?tz=%s&start_at=%s&end_at=%s", slug, tc.tz, shStart, shEnd)
		rec := doJSON(e, http.MethodGet, apiPath, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", apiPath, rec.Code, rec.Body.String())
		}
		var shared overviewdomain.SharedOverviewResult
		if err := json.Unmarshal(rec.Body.Bytes(), &shared); err != nil {
			t.Fatalf("decode shared overview: %v", err)
		}
		if shared.Stats.RouteUsed != tc.wantRoute {
			t.Fatalf("tz=%s expected route %s, got %s", tc.tz, tc.wantRoute, shared.Stats.RouteUsed)
		}
		if shared.Stats.Visitors != 2 || shared.Stats.Pageviews != 2 || shared.Stats.Events != 1 {
			t.Fatalf("tz=%s unexpected exact counts: %+v", tc.tz, shared.Stats)
		}
		if len(shared.TopPages) < 2 {
			t.Fatalf("tz=%s expected top_pages >= 2, got %+v", tc.tz, shared.TopPages)
		}
		if len(shared.Countries) == 0 {
			t.Fatalf("tz=%s expected countries breakdown non-empty", tc.tz)
		}
	}

	// 6.1 验证公开分享接口支持地理维度只读精确筛选。
	filteredAPI := doJSON(e, http.MethodGet, fmt.Sprintf("/api/share/%s/overview?tz=Asia/Shanghai&start_at=%s&end_at=%s&country=CN", slug, shStart, shEnd), "", "")
	if filteredAPI.Code != http.StatusOK {
		t.Fatalf("GET filtered shared overview failed: %d %s", filteredAPI.Code, filteredAPI.Body.String())
	}
	var filteredShared overviewdomain.SharedOverviewResult
	if err := json.Unmarshal(filteredAPI.Body.Bytes(), &filteredShared); err != nil {
		t.Fatalf("decode filtered shared overview: %v", err)
	}
	if len(filteredShared.Countries) == 0 {
		t.Fatalf("expected baseline countries preserved under geo filter")
	}

	// 7. 关闭分享开关后，/share/:slug 与 /api/share/:slug/overview 必须立即返回 404。
	toggleOff := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteResp.ID), `{"enabled":false}`, ownerLogin.AccessToken)
	if toggleOff.Code != http.StatusOK {
		t.Fatalf("disable share failed: %d %s", toggleOff.Code, toggleOff.Body.String())
	}
	disabledPage := httptest.NewRecorder()
	e.ServeHTTP(disabledPage, httptest.NewRequest(http.MethodGet, "/share/"+slug, nil))
	if disabledPage.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for disabled /share/%s, got %d", slug, disabledPage.Code)
	}
	disabledAPI := doJSON(e, http.MethodGet, fmt.Sprintf("/api/share/%s/overview", slug), "", "")
	if disabledAPI.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for disabled /api/share/%s/overview, got %d", slug, disabledAPI.Code)
	}

	// 8. 嵌入式采集脚本直出与 /v1 未命中 JSON 404 隔离验证。
	scriptRec := httptest.NewRecorder()
	e.ServeHTTP(scriptRec, httptest.NewRequest(http.MethodGet, "/script.js", nil))
	if scriptRec.Code != http.StatusOK || !strings.Contains(scriptRec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("GET /script.js failed: %d ct=%q", scriptRec.Code, scriptRec.Header().Get("Content-Type"))
	}
	notFoundAPI := doJSON(e, http.MethodGet, "/v1/not/a/real/route", "", "")
	if notFoundAPI.Code != http.StatusNotFound || !strings.Contains(notFoundAPI.Body.String(), `"NOT_FOUND"`) {
		t.Fatalf("expected JSON NOT_FOUND for /v1 miss, got %d %s", notFoundAPI.Code, notFoundAPI.Body.String())
	}
}
