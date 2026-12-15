package golden_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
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
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase1RollupXid8AndOverviewThreeTimezonesPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 rollup/overview test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 rollup/overview test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p1_rollup_%d", time.Now().UnixNano()%1_000_000)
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

	// 使用组合根内嵌顺序迁移器建表，并验证幂等重跑与校验和篡改拦截（通则 §7.2）。
	applied1, err := database.RunEmbeddedMigrations(ctx, pool, fxapp.OrderedSeatMigrations())
	if err != nil || applied1 == 0 {
		t.Fatalf("first embedded migration failed: applied=%d err=%v", applied1, err)
	}
	applied2, err := database.RunEmbeddedMigrations(ctx, pool, fxapp.OrderedSeatMigrations())
	if err != nil || applied2 != 0 {
		t.Fatalf("second embedded migration must be idempotent (0 applied), got %d err=%v", applied2, err)
	}
	tampered := []database.SeatMigrations{{
		Seat: "iam.user",
		FS: fstest.MapFS{
			"001_users.sql": {Data: []byte("-- +goose Up\nCREATE TABLE iam_users (id INT);")},
		},
	}}
	if _, err := database.RunEmbeddedMigrations(ctx, pool, tampered); !errors.Is(err, database.ErrMigrationChecksumMismatch) {
		t.Fatalf("expected ErrMigrationChecksumMismatch on tampered migration, got %v", err)
	}

	// 装配完整五域依赖（iam -> workspace -> ingest -> analytics.rollup -> analytics.overview）。
	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("rollup-k1")
	if err != nil {
		t.Fatal(err)
	}
	verifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(verifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)
	refreshUC := authncmd.NewRefresh(txMgr, sRepo, sRepo, signer)
	logoutUC := authncmd.NewLogout(txMgr, sRepo)
	authnhttp.NewHandler(loginUC, refreshUC, logoutUC, authMW).RegisterRoutes(e)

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

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	advanceUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rRepo,
	)
	rollupRunner := rollupworker.NewRunner(advanceUC, time.Second, 50)

	accessAdapter := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	shareAccessAdapter := fxapp.NewShareSiteAccessAdapter(wRepo)
	overviewUC := overviewquery.NewGetOverview(txMgr, txMgr, accessAdapter, oRepo)
	activeUC := overviewquery.NewGetActive(txMgr, accessAdapter, oRepo)
	metricsUC := overviewquery.NewGetMetrics(txMgr, txMgr, accessAdapter, oRepo)
	sessionsUC := overviewquery.NewListSessions(txMgr, accessAdapter, oRepo)
	eventsUC := overviewquery.NewListEvents(txMgr, txMgr, accessAdapter, oRepo)
	sharedUC := overviewquery.NewGetSharedOverview(txMgr, txMgr, shareAccessAdapter, oRepo)
	overviewhttp.NewHandler(overviewUC, activeUC, metricsUC, sessionsUC, eventsUC, sharedUC, authMW).RegisterRoutes(e)

	// 1. 建立两名独立租户用户（owner 与 outsider），验证多租户隔离。
	passHash, err := hasher.Hash("RollupPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.New()
	outsiderID := uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		if err := uRepo.Create(txCtx, userdomain.User{ID: ownerID, Username: "owner", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return uRepo.Create(txCtx, userdomain.User{ID: outsiderID, Username: "outsider", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}

	ownerLogin, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "owner", Password: "RollupPass2026!"})
	if err != nil {
		t.Fatal(err)
	}
	outsiderLogin, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "outsider", Password: "RollupPass2026!"})
	if err != nil {
		t.Fatal(err)
	}

	// 2. 创建主报表时区为 Asia/Shanghai 的站点。
	siteRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Global Site","domain":"global.example.com","report_timezone":"Asia/Shanghai"}`,
		ownerLogin.AccessToken,
	)
	if siteRec.Code != http.StatusOK {
		t.Fatalf("create site failed: %d %s", siteRec.Code, siteRec.Body.String())
	}
	var siteResp struct {
		ID uuid.UUID `json:"ID"`
	}
	if err := json.Unmarshal(siteRec.Body.Bytes(), &siteResp); err != nil {
		t.Fatal(err)
	}
	siteID := siteResp.ID

	// 3. 构造跨越 2026-03-08 美国夏令时 23h 换时日的多访客事件批次（含 NULL referrer、UTM 与自定义事件），以及 2 条实时活跃事件。
	saltPeriod := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	sessA := uuid.New()
	sessB := uuid.New()
	sessC := uuid.New()
	sessLive := uuid.New()
	now := time.Now().UTC()

	batchEvents := []eventdomain.NormalizedEvent{
		// 2026-03-07 18:30 UTC == 2026-03-08 02:30 Shanghai == 2026-03-07 13:30 New York == 2026-03-08 00:00 Kolkata
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: sessA, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", ReferrerDomain: "", UTMSource: "github", Browser: "chrome", CreatedAt: time.Date(2026, 3, 7, 18, 30, 0, 0, time.UTC)},
		// 2026-03-08 06:30 UTC == 2026-03-08 14:30 Shanghai == 2026-03-08 01:30 New York (DST 前) == 2026-03-08 12:00 Kolkata
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: sessA, VisitID: uuid.New(), EventType: 1, URLPath: "/docs", ReferrerDomain: "google.com", UTMSource: "organic", Browser: "chrome", CreatedAt: time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC)},
		// 2026-03-08 07:30 UTC == 2026-03-08 15:30 Shanghai == 2026-03-08 03:30 New York (DST 后) == 2026-03-08 13:00 Kolkata
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: sessB, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", ReferrerDomain: "", UTMSource: "github", Browser: "safari", CreatedAt: time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC)},
		// 2026-03-08 17:15 UTC == 2026-03-09 01:15 Shanghai == 2026-03-08 13:15 New York == 2026-03-08 22:45 Kolkata
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: sessC, VisitID: uuid.New(), EventType: 1, URLPath: "/blog", ReferrerDomain: "news.ycombinator.com", UTMSource: "hn", Browser: "firefox", CreatedAt: time.Date(2026, 3, 8, 17, 15, 0, 0, time.UTC)},
		// 自定义事件（event_type=2，不计入 pageviews，计入 events 与 visitors）
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: sessB, VisitID: uuid.New(), EventType: 2, URLPath: "/pricing", EventName: "cta_click", UTMSource: "github", Browser: "safari", CreatedAt: time.Date(2026, 3, 8, 7, 40, 0, 0, time.UTC)},
		// 近 5 分钟实时事件（验证 /active）
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: eventdomain.MonthSaltPeriod(now), SessionID: sessLive, VisitID: uuid.New(), EventType: 1, URLPath: "/live", Browser: "chrome", CreatedAt: now.Add(-5 * time.Minute)},
	}

	if _, err := flushUC.Handle(ctx, batchEvents); err != nil {
		t.Fatalf("flush events failed: %v", err)
	}

	// 4. 驱动 analytics.rollup 按 xid8 安全水位推进，并验证幂等性（第二次运行处理 0 批）。
	res1, err := rollupRunner.RunOnce(ctx)
	if err != nil || !res1.LockAcquired || res1.BatchesProcessed != 1 || res1.EventsAggregated != len(batchEvents) {
		t.Fatalf("first rollup unexpected result: %+v err=%v", res1, err)
	}
	res2, err := rollupRunner.RunOnce(ctx)
	if err != nil || res2.BatchesProcessed != 0 {
		t.Fatalf("second rollup should be idempotent (0 batches), got %+v err=%v", res2, err)
	}

	// 5. 三时区精确对账：窗口 [2026-03-07T16:00:00Z, 2026-03-09T16:00:00Z) == 上海 2026-03-08 00:00 至 2026-03-10 00:00（整自然日）。
	shStart := "2026-03-07T16:00:00Z"
	shEnd := "2026-03-09T16:00:00Z"

	// 5a. Asia/Shanghai（站点主报表时区整自然日）-> 必须命中 site_tz_bitmap，误差 = 0。
	shStats := fetchStats(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"Asia/Shanghai"}, "start_at": {shStart}, "end_at": {shEnd}})
	if shStats.RouteUsed != overviewdomain.RouteSiteTZBitmap {
		t.Fatalf("Asia/Shanghai expected route site_tz_bitmap, got %s", shStats.RouteUsed)
	}
	assertExactMatchesRawSQL(t, ctx, pool, siteID, shStart, shEnd, "", shStats)

	// 5b. America/New_York（跨整点时区，跨越 2026-03-08 23h DST）-> 必须命中 utc_hourly_splice，按日时序误差 = 0。
	nySeries := fetchTimeSeries(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"America/New_York"}, "start_at": {shStart}, "end_at": {shEnd}})
	if nySeries.RouteUsed != overviewdomain.RouteUTCHourlySplice {
		t.Fatalf("America/New_York expected route utc_hourly_splice, got %s", nySeries.RouteUsed)
	}
	assertDailySeriesMatchesRawSQL(t, ctx, pool, siteID, "America/New_York", shStart, shEnd, nySeries.Series)

	// 5c. Asia/Kolkata（+05:30 非整点偏移）-> 必须强制回落 hypercore_exact，误差 = 0。
	inStats := fetchStats(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"Asia/Kolkata"}, "start_at": {shStart}, "end_at": {shEnd}})
	if inStats.RouteUsed != overviewdomain.RouteHypercoreExact {
		t.Fatalf("Asia/Kolkata expected route hypercore_exact, got %s", inStats.RouteUsed)
	}
	assertExactMatchesRawSQL(t, ctx, pool, siteID, shStart, shEnd, "", inStats)

	// 5d. 单维等值筛选（url_path=/pricing，<=90d）-> 命中 dim_uv_hourly (utc_hourly_splice)，误差 = 0。
	singleDimStats := fetchStats(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"Asia/Shanghai"}, "start_at": {shStart}, "end_at": {shEnd}, "url_path": {"/pricing"}})
	if singleDimStats.RouteUsed != overviewdomain.RouteUTCHourlySplice {
		t.Fatalf("single-dim expected route utc_hourly_splice, got %s", singleDimStats.RouteUsed)
	}
	assertExactMatchesRawSQL(t, ctx, pool, siteID, shStart, shEnd, "AND url_path = '/pricing'", singleDimStats)

	// 5e. 双事件维 AND（url_path=/pricing & utm_source=github）-> 严禁走位图，必须回落 hypercore_exact，误差 = 0。
	twoEventStats := fetchStats(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"Asia/Shanghai"}, "start_at": {shStart}, "end_at": {shEnd}, "url_path": {"/pricing"}, "utm_source": {"github"}})
	if twoEventStats.RouteUsed != overviewdomain.RouteHypercoreExact {
		t.Fatalf("two-event-dim AND expected route hypercore_exact, got %s", twoEventStats.RouteUsed)
	}
	assertExactMatchesRawSQL(t, ctx, pool, siteID, shStart, shEnd, "AND url_path = '/pricing' AND utm_source = 'github'", twoEventStats)

	// 5f. 负向筛选 referrer_neq=google.com -> 必须走 COALESCE 包含 NULL referrer 事件，误差 = 0。
	neqStats := fetchStats(t, e, siteID, ownerLogin.AccessToken, url.Values{"tz": {"Asia/Shanghai"}, "start_at": {shStart}, "end_at": {shEnd}, "referrer_neq": {"google.com"}})
	if neqStats.RouteUsed != overviewdomain.RouteHypercoreExact {
		t.Fatalf("negative filter expected route hypercore_exact, got %s", neqStats.RouteUsed)
	}
	assertExactMatchesRawSQL(t, ctx, pool, siteID, shStart, shEnd, "AND COALESCE(referrer_domain, '') != 'google.com'", neqStats)

	// 6. Realtime /active 30m 实时活跃精确访客验证。
	activeRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/active", siteID), "", ownerLogin.AccessToken)
	if activeRec.Code != http.StatusOK {
		t.Fatalf("/active failed: %d %s", activeRec.Code, activeRec.Body.String())
	}
	var activeOut overviewdomain.ActiveVisitors
	if err := json.Unmarshal(activeRec.Body.Bytes(), &activeOut); err != nil {
		t.Fatal(err)
	}
	if activeOut.Visitors != 1 || activeOut.WindowMinutes != 30 {
		t.Fatalf("expected 1 active visitor in 30m window, got %+v", activeOut)
	}

	// 7. 维度排行 /metrics、会话明细 /sessions、事件明细 /events 与白名单拦截验证。
	metricsRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/metrics?type=url_path&start_at=%s&end_at=%s", siteID, shStart, shEnd), "", ownerLogin.AccessToken)
	if metricsRec.Code != http.StatusOK {
		t.Fatalf("/metrics failed: %d %s", metricsRec.Code, metricsRec.Body.String())
	}
	var metricsResp struct {
		Items []overviewdomain.MetricItem `json:"items"`
	}
	if err := json.Unmarshal(metricsRec.Body.Bytes(), &metricsResp); err != nil || len(metricsResp.Items) < 3 {
		t.Fatalf("unexpected /metrics response: %+v err=%v", metricsResp, err)
	}
	if metricsResp.Items[0].Value != "/pricing" || metricsResp.Items[0].Visitors != 2 {
		t.Fatalf("expected top url_path=/pricing with 2 exact visitors, got %+v", metricsResp.Items[0])
	}

	badDimRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/metrics?type=password_hash&start_at=%s&end_at=%s", siteID, shStart, shEnd), "", ownerLogin.AccessToken)
	if badDimRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-whitelisted metric dimension, got %d", badDimRec.Code)
	}

	sessionsRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/sessions?start_at=%s&end_at=%s", siteID, shStart, shEnd), "", ownerLogin.AccessToken)
	if sessionsRec.Code != http.StatusOK {
		t.Fatalf("/sessions failed: %d %s", sessionsRec.Code, sessionsRec.Body.String())
	}
	var sessionsResp struct {
		Items []overviewdomain.SessionSummaryItem `json:"items"`
	}
	if err := json.Unmarshal(sessionsRec.Body.Bytes(), &sessionsResp); err != nil || len(sessionsResp.Items) == 0 {
		t.Fatalf("expected non-empty /sessions items, got %+v err=%v", sessionsResp, err)
	}

	eventsRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/events?start_at=%s&end_at=%s&limit=10", siteID, shStart, shEnd), "", ownerLogin.AccessToken)
	if eventsRec.Code != http.StatusOK {
		t.Fatalf("/events failed: %d %s", eventsRec.Code, eventsRec.Body.String())
	}
	var eventsResp struct {
		Items []overviewdomain.EventDetailItem `json:"items"`
	}
	if err := json.Unmarshal(eventsRec.Body.Bytes(), &eventsResp); err != nil || len(eventsResp.Items) != 5 {
		t.Fatalf("expected 5 events in window, got %d err=%v", len(eventsResp.Items), err)
	}

	// 8. 跨租户越权访问必须返回 403 FORBIDDEN。
	forbidRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/stats?start_at=%s&end_at=%s", siteID, shStart, shEnd), "", outsiderLogin.AccessToken)
	if forbidRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-tenant access, got %d body=%s", forbidRec.Code, forbidRec.Body.String())
	}
}

func fetchStats(t *testing.T, h http.Handler, siteID uuid.UUID, token string, q url.Values) overviewdomain.OverviewStats {
	t.Helper()
	rec := doJSON(h, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/stats?%s", siteID, q.Encode()), "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /stats (%s) failed: %d %s", q.Encode(), rec.Code, rec.Body.String())
	}
	var out overviewdomain.OverviewStats
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	return out
}

type timeSeriesResp struct {
	RouteUsed overviewdomain.QueryRoute        `json:"route_used"`
	Series    []overviewdomain.TimeSeriesPoint `json:"series"`
}

func fetchTimeSeries(t *testing.T, h http.Handler, siteID uuid.UUID, token string, q url.Values) timeSeriesResp {
	t.Helper()
	rec := doJSON(h, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/timeseries?%s", siteID, q.Encode()), "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /timeseries (%s) failed: %d %s", q.Encode(), rec.Code, rec.Body.String())
	}
	var out timeSeriesResp
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode timeseries: %v", err)
	}
	return out
}

func assertExactMatchesRawSQL(t *testing.T, ctx context.Context, pool *pgxpool.Pool, siteID uuid.UUID, startRFC, endRFC, extraWhere string, got overviewdomain.OverviewStats) {
	t.Helper()
	var wantPV int64
	var wantUV uint64
	sqlStr := fmt.Sprintf(`
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint,
			COALESCE(COUNT(DISTINCT session_seq), 0)::bigint
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2::timestamptz
		  AND created_at < $3::timestamptz
		  %s
	`, extraWhere)
	if err := pool.QueryRow(ctx, sqlStr, siteID, startRFC, endRFC).Scan(&wantPV, &wantUV); err != nil {
		t.Fatalf("ground-truth SQL failed: %v", err)
	}
	if got.Pageviews != wantPV || got.Visitors != wantUV {
		t.Fatalf("route=%s mismatch: got pv=%d uv=%d, want pv=%d uv=%d", got.RouteUsed, got.Pageviews, got.Visitors, wantPV, wantUV)
	}

	var wantVisits, wantBounces, wantDurSec int64
	visitSQL := fmt.Sprintf(`
		SELECT
			COALESCE(COUNT(*), 0)::bigint,
			COALESCE(COUNT(*) FILTER (WHERE pv_count <= 1), 0)::bigint,
			ROUND(COALESCE(SUM(EXTRACT(EPOCH FROM (max_ts - min_ts))), 0))::bigint
		FROM (
			SELECT
				visit_id,
				COUNT(*) FILTER (WHERE event_type = 1) AS pv_count,
				MIN(created_at) AS min_ts,
				MAX(created_at) AS max_ts
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2::timestamptz
			  AND created_at < $3::timestamptz
			  %s
			GROUP BY visit_id
		) v
	`, extraWhere)
	if err := pool.QueryRow(ctx, visitSQL, siteID, startRFC, endRFC).Scan(&wantVisits, &wantBounces, &wantDurSec); err != nil {
		t.Fatalf("ground-truth visit SQL failed: %v", err)
	}
	if got.Visits != wantVisits || got.Bounces != wantBounces || got.TotalDurationSec != wantDurSec {
		t.Fatalf("route=%s visit mismatch: got visits=%d bounces=%d dur=%d, want visits=%d bounces=%d dur=%d",
			got.RouteUsed, got.Visits, got.Bounces, got.TotalDurationSec, wantVisits, wantBounces, wantDurSec)
	}
}

func assertDailySeriesMatchesRawSQL(t *testing.T, ctx context.Context, pool *pgxpool.Pool, siteID uuid.UUID, tz, startRFC, endRFC string, got []overviewdomain.TimeSeriesPoint) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT
			to_char((created_at AT TIME ZONE $2)::date, 'YYYY-MM-DD') AS day,
			COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pv,
			COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS uv
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $3::timestamptz
		  AND created_at < $4::timestamptz
		GROUP BY 1
		ORDER BY 1 ASC
	`, siteID, tz, startRFC, endRFC)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var want []overviewdomain.TimeSeriesPoint
	for rows.Next() {
		var pt overviewdomain.TimeSeriesPoint
		if err := rows.Scan(&pt.Date, &pt.Pageviews, &pt.Visitors); err != nil {
			t.Fatal(err)
		}
		want = append(want, pt)
	}
	if len(got) != len(want) {
		t.Fatalf("series length mismatch (%s): got=%+v want=%+v", tz, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("series day[%d] mismatch (%s): got=%+v want=%+v", i, tz, got[i], want[i])
		}
	}
}
