package golden_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	reporthttp "umami-go/internal/analytics/report/interfaces/http"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
	apikeycmd "umami-go/internal/iam/apikey/application/command"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeyrepo "umami-go/internal/iam/apikey/infrastructure/repository"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventratelimit "umami-go/internal/ingest/event/infrastructure/ratelimit"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventhttp "umami-go/internal/ingest/event/interfaces/http"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	settingsdomain "umami-go/internal/platform/settings/domain"
	settingsworker "umami-go/internal/platform/settings/interfaces/worker"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

type atomicTestRateLimit struct {
	limit atomic.Int64
}

func (a *atomicTestRateLimit) MaxEventsPerMinute() int {
	return int(a.limit.Load())
}

func TestPhase4UmamiParityRateLimitEventDataGoalsJourneyCompatResetAndRetentionPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 phase4 parity test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 phase4 parity test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p4_parity_%d", time.Now().UnixNano()%1_000_000)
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

	tmpDir := t.TempDir()
	walBuf, err := eventwal.Open(filepath.Join(tmpDir, "lane1.wal"), eventwal.DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = walBuf.Close() }()

	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	kRepo := apikeyrepo.NewAPIKeyRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	teleRepo := telerepo.NewTelemetryRepo()
	vitRepo := vitalsrepo.NewVitalsRepo()
	rollRepo := rolluprepo.NewRollupRepo()
	ovRepo := overviewrepo.NewOverviewRepo()
	repRepo := reportrepo.NewReportRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("p4-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	apiKeyVerifier := apikeyquery.NewVerifyAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo))
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, apiKeyVerifier)

	e := fxapp.NewEcho(config.EnvConfig{UmamiCompatAPIEnabled: true})

	// 1. 装配动态限流与泳道 1 采集路由。
	rateSource := &atomicTestRateLimit{}
	rateSource.limit.Store(3)
	siteLookup := fxapp.NewWebsiteLookupAdapter(txMgr, wRepo)
	eventhttp.NewHandler(siteLookup, walBuf, "p4-salt").
		WithRateLimiter(eventratelimit.NewTokenBucketLimiter(rateSource)).
		RegisterRoutes(e)

	// 2. 装配站点管理与重置路由。
	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	dataPurger := fxapp.NewWebsiteDataPurgerAdapter(evRepo, teleRepo, vitRepo, rollRepo)
	createSiteUC := websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm)
	updateSiteUC := websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm)
	deleteSiteUC := websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm)
	resetSiteUC := websitecmd.NewResetWebsite(txMgr, wRepo, teamPerm, dataPurger)
	shareSiteUC := websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm)
	assignTeamUC := websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm)
	listSiteUC := websitequery.NewListWebsites(txMgr, wRepo, teamPerm)
	websitehttp.NewHandler(createSiteUC, updateSiteUC, deleteSiteUC, shareSiteUC, assignTeamUC, listSiteUC, authMW).
		WithReset(resetSiteUC).
		RegisterRoutes(e)

	// 3. 装配概览、事件属性聚合与可选 Umami 兼容只读层。
	ovAccess := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	getOvUC := overviewquery.NewGetOverview(txMgr, txMgr, ovAccess, ovRepo)
	getActUC := overviewquery.NewGetActive(txMgr, ovAccess, ovRepo)
	getMetUC := overviewquery.NewGetMetrics(txMgr, txMgr, ovAccess, ovRepo)
	listSessUC := overviewquery.NewListSessions(txMgr, ovAccess, ovRepo)
	listEvUC := overviewquery.NewListEvents(txMgr, txMgr, ovAccess, ovRepo)
	getEvDataUC := overviewquery.NewGetEventData(txMgr, txMgr, ovAccess, ovRepo)
	shareAccess := fxapp.NewShareSiteAccessAdapter(wRepo)
	getShareUC := overviewquery.NewGetSharedOverview(txMgr, txMgr, shareAccess, ovRepo)
	getLifetimeUC := overviewquery.NewGetLifetime(txMgr, ovAccess, ovRepo)
	getSharedTotalsUC := overviewquery.NewGetSharedTotals(txMgr, shareAccess, ovRepo)
	overviewhttp.NewHandler(getOvUC, getActUC, getMetUC, listSessUC, listEvUC, getShareUC, authMW).
		WithEventData(getEvDataUC).
		WithLifetime(getLifetimeUC, getSharedTotalsUC).
		RegisterRoutes(e)
	overviewhttp.NewCompatHandler(
		true,
		getOvUC,
		getActUC,
		getMetUC,
		getEvDataUC,
		fxapp.NewOverviewVisibleWebsitesAdapter(txMgr, wRepo, tRepo),
		authMW,
	).RegisterRoutes(e)

	// 4. 装配 Goals 与 Journey 高级报表路由。
	repAccess := fxapp.NewReportWebsiteAccessAdapter(wRepo, tRepo)
	reporthttp.NewHandler(
		reportquery.NewRunFunnel(txMgr, txMgr, repAccess, repRepo),
		reportquery.NewRunRetention(txMgr, txMgr, repAccess, repRepo),
		reportquery.NewRunAttribution(txMgr, txMgr, repAccess, repRepo),
		authMW,
	).WithGoalsAndJourney(
		reportquery.NewRunGoals(txMgr, txMgr, repAccess, repRepo),
		reportquery.NewRunJourney(txMgr, txMgr, repAccess, repRepo),
	).RegisterRoutes(e)

	// 初始化用户与两个隔离站点（siteA / siteB）。
	passHash, err := hasher.Hash("Phase4Pass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerID := idgen.MustNewV7()
	now := time.Now().UTC()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		return uRepo.Create(txCtx, userdomain.User{
			ID:           ownerID,
			Username:     "p4owner",
			PasswordHash: passHash,
			Role:         userdomain.RoleAdmin,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		t.Fatal(err)
	}
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)
	tokRes, err := loginUC.Handle(ctx, authncmd.LoginInput{
		Username: "p4owner",
		Password: "Phase4Pass2026!",
		ClientID: "golden-p4",
	})
	if err != nil {
		t.Fatal(err)
	}
	jwtTok := tokRes.AccessToken

	// 签发两把 API Key：一把同时含 websites:read + analytics:read，一把仅含 websites:read 验证权限隔离。
	issueKeyUC := apikeycmd.NewCreateAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo))
	fullKeyRes, err := issueKeyUC.Handle(ctx, apikeycmd.CreateAPIKeyInput{
		UserID: ownerID,
		Name:   "compat-full",
		Scopes: []string{"websites:read", "analytics:read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	narrowKeyRes, err := issueKeyUC.Handle(ctx, apikeycmd.CreateAPIKeyInput{
		UserID: ownerID,
		Name:   "compat-sites-only",
		Scopes: []string{"websites:read"},
	})
	if err != nil {
		t.Fatal(err)
	}

	siteA, err := createSiteUC.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerID, Name: "Site A", Domain: "a.example.com", ReportTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	siteA, err = shareSiteUC.Handle(ctx, websitecmd.UpdateShareInput{
		UserID: ownerID, WebsiteID: siteA.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	siteB, err := createSiteUC.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerID, Name: "Site B", Domain: "b.example.com", ReportTimezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}

	sendEvent := func(body any, clientIP string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/send", bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36")
		req.Header.Set("X-Forwarded-For", clientIP)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}

	// === 场景 1：单站点令牌桶动态限流 + identify 与 tag 属性增强 ===
	baseTS := now.Add(-15 * time.Minute)
	r1 := sendEvent(map[string]any{
		"type": "event",
		"payload": map[string]any{
			"website":   siteA.ID.String(),
			"url":       "/",
			"hostname":  "a.example.com",
			"tag":       "spring26",
			"timestamp": baseTS.UnixMilli(),
		},
	}, "198.51.100.11")
	if r1.Code != http.StatusOK {
		t.Fatalf("event 1 expected 200, got %d: %s", r1.Code, r1.Body.String())
	}
	r2 := sendEvent(map[string]any{
		"type": "event",
		"payload": map[string]any{
			"website":   siteA.ID.String(),
			"url":       "/pricing",
			"hostname":  "a.example.com",
			"name":      "cta_signup",
			"data":      map[string]any{"plan": "pro", "billing": "annual"},
			"timestamp": baseTS.Add(1 * time.Minute).UnixMilli(),
		},
	}, "198.51.100.11")
	if r2.Code != http.StatusOK {
		t.Fatalf("event 2 expected 200, got %d: %s", r2.Code, r2.Body.String())
	}
	r3 := sendEvent(map[string]any{
		"type": "identify",
		"payload": map[string]any{
			"website":   siteA.ID.String(),
			"url":       "/pricing",
			"hostname":  "a.example.com",
			"id":        "usr_101",
			"data":      map[string]any{"tier": "enterprise"},
			"timestamp": baseTS.Add(2 * time.Minute).UnixMilli(),
		},
	}, "198.51.100.11")
	if r3.Code != http.StatusOK {
		t.Fatalf("identify event expected 200, got %d: %s", r3.Code, r3.Body.String())
	}

	// 第 4 条命中 3/min 限流并返回 429 + Retry-After。
	r4 := sendEvent(map[string]any{
		"type": "event",
		"payload": map[string]any{
			"website":  siteA.ID.String(),
			"url":      "/docs",
			"hostname": "a.example.com",
		},
	}, "198.51.100.11")
	if r4.Code != http.StatusTooManyRequests || r4.Header().Get("Retry-After") == "" {
		t.Fatalf("4th event on siteA expected 429 with Retry-After, got %d hdr=%q", r4.Code, r4.Header().Get("Retry-After"))
	}

	// 批量入口对配额耗尽站点同样返回 429。
	batchBody, _ := json.Marshal([]map[string]any{
		{"type": "event", "payload": map[string]any{"website": siteA.ID.String(), "url": "/a", "hostname": "a.example.com"}},
	})
	batchReq := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewReader(batchBody))
	batchReq.Header.Set("Content-Type", "application/json")
	batchReq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/126.0.0.0 Safari/537.36")
	batchRec := httptest.NewRecorder()
	e.ServeHTTP(batchRec, batchReq)
	if batchRec.Code != http.StatusTooManyRequests {
		t.Fatalf("batch on rate-limited siteA expected 429, got %d: %s", batchRec.Code, batchRec.Body.String())
	}

	// 站点 B 配额独立，仍返回 200。
	rb := sendEvent(map[string]any{
		"type": "event",
		"payload": map[string]any{
			"website":   siteB.ID.String(),
			"url":       "/b-home",
			"hostname":  "b.example.com",
			"timestamp": baseTS.UnixMilli(),
		},
	}, "198.51.100.99")
	if rb.Code != http.StatusOK {
		t.Fatalf("siteB should remain unaffected by siteA rate limit, got %d", rb.Code)
	}

	// 运行期调高阈值后站点 A 立即恢复受理，并补发多步路径用于 Goals & Journey 验证。
	rateSource.limit.Store(1000)
	journeyEvents := []struct {
		ip   string
		url  string
		name string
		data map[string]any
		off  time.Duration
	}{
		// Visitor 1 连续刷新 /，再跳转 /pricing -> /checkout
		{"198.51.100.11", "/", "", nil, 30 * time.Second},
		{"198.51.100.11", "/pricing", "", nil, 45 * time.Second},
		{"198.51.100.11", "/checkout", "", nil, 90 * time.Second},
		// Visitor 2: / -> /pricing -> /docs + cta_signup(plan=team)
		{"198.51.100.22", "/", "", nil, 10 * time.Second},
		{"198.51.100.22", "/pricing", "", nil, 50 * time.Second},
		{"198.51.100.22", "/docs", "", nil, 80 * time.Second},
		{"198.51.100.22", "/pricing", "cta_signup", map[string]any{"plan": "team"}, 95 * time.Second},
	}
	for _, je := range journeyEvents {
		rec := sendEvent(map[string]any{
			"type": "event",
			"payload": map[string]any{
				"website":   siteA.ID.String(),
				"url":       je.url,
				"hostname":  "a.example.com",
				"name":      je.name,
				"data":      je.data,
				"timestamp": baseTS.Add(je.off).UnixMilli(),
			},
		}, je.ip)
		if rec.Code != http.StatusOK {
			t.Fatalf("raised-limit send failed: %d %s", rec.Code, rec.Body.String())
		}
	}

	// 刷新 WAL 入库并推进 rollup 水位。
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	evs, ack, err := walBuf.DequeueBatch(500)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flushUC.Handle(ctx, evs); err != nil {
		t.Fatal(err)
	}
	if err := ack(); err != nil {
		t.Fatal(err)
	}
	advUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rollRepo,
	)
	if _, err := rollupworker.NewRunner(advUC, time.Second, 50).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	startStr := now.Add(-2 * time.Hour).Format(time.RFC3339)
	endStr := now.Add(1 * time.Hour).Format(time.RFC3339)

	// === 场景 2：事件属性聚合（Event Data） ===
	evDataRec := doAuthedJSON(t, e, http.MethodGet,
		fmt.Sprintf("/v1/analytics/overview/me/%s/event-data?start_at=%s&end_at=%s", siteA.ID, startStr, endStr),
		jwtTok, nil)
	if evDataRec.Code != http.StatusOK {
		t.Fatalf("event-data expected 200, got %d: %s", evDataRec.Code, evDataRec.Body.String())
	}
	var evDataRes overviewdomain.EventDataResult
	if err := json.Unmarshal(evDataRec.Body.Bytes(), &evDataRes); err != nil {
		t.Fatal(err)
	}
	if evDataRes.TotalEvents != 4 {
		t.Fatalf("expected 4 events with props (1 tagged pageview + 2 cta_signup + 1 $identify), got %d", evDataRes.TotalEvents)
	}
	foundPlanKey := false
	foundIdentifyKey := false
	for _, p := range evDataRes.Properties {
		if p.EventName == "cta_signup" && p.PropertyKey == "plan" && p.UniqueValues == 2 && p.Visitors == 2 {
			foundPlanKey = true
		}
		if p.EventName == "$identify" && p.PropertyKey == "distinct_id" && p.Total == 1 {
			foundIdentifyKey = true
		}
	}
	if !foundPlanKey || !foundIdentifyKey {
		t.Fatalf("expected plan(unique=2,uv=2) and $identify.distinct_id in properties, got %+v", evDataRes.Properties)
	}

	// === 场景 3：Goals 与 Journey 报表 ===
	goalsRec := doAuthedJSON(t, e, http.MethodPost,
		fmt.Sprintf("/v1/analytics/report/me/%s/goals", siteA.ID),
		jwtTok,
		map[string]any{
			"start_at": startStr,
			"end_at":   endStr,
			"goals": []reportdomain.GoalSpec{
				{Name: "定价页", Type: reportdomain.StepTypePath, Value: "/pricing"},
				{Name: "结账页", Type: reportdomain.StepTypePath, Value: "/checkout"},
				{Name: "注册点击", Type: reportdomain.StepTypeEvent, Value: "cta_signup"},
			},
		},
	)
	if goalsRec.Code != http.StatusOK {
		t.Fatalf("goals expected 200, got %d: %s", goalsRec.Code, goalsRec.Body.String())
	}
	var goalsRes reportdomain.GoalsResult
	if err := json.Unmarshal(goalsRec.Body.Bytes(), &goalsRes); err != nil {
		t.Fatal(err)
	}
	if goalsRes.TotalVisitors != 2 || len(goalsRes.Goals) != 3 {
		t.Fatalf("unexpected goals summary: %+v", goalsRes)
	}
	if goalsRes.Goals[0].Visitors != 2 || goalsRes.Goals[0].ConversionRate != 100 ||
		goalsRes.Goals[1].Visitors != 1 || goalsRes.Goals[1].ConversionRate != 50 ||
		goalsRes.Goals[2].Visitors != 2 || goalsRes.Goals[2].Completions != 2 {
		t.Fatalf("unexpected goals metrics: %+v", goalsRes.Goals)
	}

	journeyRec := doAuthedJSON(t, e, http.MethodPost,
		fmt.Sprintf("/v1/analytics/report/me/%s/journey", siteA.ID),
		jwtTok,
		map[string]any{
			"start_at":   startStr,
			"end_at":     endStr,
			"steps":      4,
			"start_path": "/",
		},
	)
	if journeyRec.Code != http.StatusOK {
		t.Fatalf("journey expected 200, got %d: %s", journeyRec.Code, journeyRec.Body.String())
	}
	var journeyRes reportdomain.JourneyResult
	if err := json.Unmarshal(journeyRec.Body.Bytes(), &journeyRes); err != nil {
		t.Fatal(err)
	}
	if journeyRes.TotalVisits != 2 || len(journeyRes.Paths) != 2 {
		t.Fatalf("expected 2 collapsed journey paths starting from /, got %+v", journeyRes)
	}
	for _, p := range journeyRes.Paths {
		// 确认连续 / 刷新已被折叠，不会出现 ["/", "/", ...]
		if len(p.Steps) < 2 || p.Steps[0] != "/" || p.Steps[1] != "/pricing" {
			t.Fatalf("expected consecutive reloads collapsed to / -> /pricing -> ..., got %+v", p.Steps)
		}
	}

	// === 场景 4：可选 Umami 生态只读兼容层（/api/me、/api/websites/...） ===
	unauthRec := doAuthedJSON(t, e, http.MethodGet, "/api/websites", "", nil)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("compat /api/websites without auth expected 401, got %d", unauthRec.Code)
	}
	compatSitesRec := doAuthedJSON(t, e, http.MethodGet, "/api/websites", fullKeyRes.RawKey, nil)
	if compatSitesRec.Code != http.StatusOK {
		t.Fatalf("compat /api/websites with API Key expected 200, got %d: %s", compatSitesRec.Code, compatSitesRec.Body.String())
	}
	var compatSitesBody struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(compatSitesRec.Body.Bytes(), &compatSitesBody)
	if compatSitesBody.Count != 2 {
		t.Fatalf("expected 2 sites from compat /api/websites, got %d", compatSitesBody.Count)
	}

	// 缺少 analytics:read 作用域的 API Key 访问统计必须被 403 拒绝。
	forbiddenStatsRec := doAuthedJSON(t, e, http.MethodGet,
		fmt.Sprintf("/api/websites/%s/stats?startAt=%d&endAt=%d", siteA.ID, now.Add(-2*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()),
		narrowKeyRes.RawKey, nil)
	if forbiddenStatsRec.Code != http.StatusForbidden {
		t.Fatalf("narrow-scope key on compat stats expected 403, got %d", forbiddenStatsRec.Code)
	}

	compatStatsRec := doAuthedJSON(t, e, http.MethodGet,
		fmt.Sprintf("/api/websites/%s/stats?startAt=%d&endAt=%d", siteA.ID, now.Add(-2*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()),
		fullKeyRes.RawKey, nil)
	if compatStatsRec.Code != http.StatusOK {
		t.Fatalf("compat stats expected 200, got %d: %s", compatStatsRec.Code, compatStatsRec.Body.String())
	}
	var compatStats struct {
		Visitors struct {
			Value int64 `json:"value"`
		} `json:"visitors"`
	}
	_ = json.Unmarshal(compatStatsRec.Body.Bytes(), &compatStats)
	if compatStats.Visitors.Value != 2 {
		t.Fatalf("compat stats expected 2 exact visitors, got %d", compatStats.Visitors.Value)
	}

	compatEventDataRec := doAuthedJSON(t, e, http.MethodGet,
		fmt.Sprintf("/api/websites/%s/event-data/events?startAt=%d&endAt=%d&event=cta_signup&propertyName=plan",
			siteA.ID, now.Add(-2*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()),
		fullKeyRes.RawKey, nil)
	if compatEventDataRec.Code != http.StatusOK {
		t.Fatalf("compat event-data expected 200, got %d: %s", compatEventDataRec.Code, compatEventDataRec.Body.String())
	}
	var compatED []map[string]any
	_ = json.Unmarshal(compatEventDataRec.Body.Bytes(), &compatED)
	if len(compatED) != 2 {
		t.Fatalf("compat event-data expected 2 plan values (pro/team), got %+v", compatED)
	}

	// === 场景 5：重置站点统计数据（Reset Website Data）与跨站隔离 ===
	errRec, _ := teledomain.BuildErrorRecord(teledomain.ErrorInput{
		WebsiteID: siteA.ID, URLPath: "/pricing", Name: "TypeError", Message: "boom",
	}, now)
	if _, err := telecmd.NewFlushTelemetry(txMgr, teleRepo, wRepo).Handle(ctx, []teledomain.ErrorRecord{errRec}); err != nil {
		t.Fatal(err)
	}
	vitRec, _ := vitalsdomain.BuildVitalRecord(vitalsdomain.VitalInput{
		WebsiteID: siteA.ID, URLPath: "/", MetricName: "LCP", MetricValue: 1200,
	}, now)
	if _, err := vitalscmd.NewFlushVitals(txMgr, vitRepo, wRepo).Handle(ctx, []vitalsdomain.VitalRecord{vitRec}); err != nil {
		t.Fatal(err)
	}

	resetRec := doAuthedJSON(t, e, http.MethodPost, fmt.Sprintf("/v1/workspace/website/me/%s/reset", siteA.ID), jwtTok, nil)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset website expected 200, got %d: %s", resetRec.Code, resetRec.Body.String())
	}
	var resetSite websitedomain.Website
	if err := json.Unmarshal(resetRec.Body.Bytes(), &resetSite); err != nil {
		t.Fatal(err)
	}
	if resetSite.ID != siteA.ID || resetSite.ShareID != siteA.ShareID || resetSite.ResetAt == nil {
		t.Fatalf("reset must preserve ID/ShareID and populate ResetAt, got %+v", resetSite)
	}

	// 验证 siteA 全部统计与遥测表归零，siteB 完好无损。
	for _, tbl := range []string{"ingest_website_events", "analytics_cagg_uv_hourly", "ingest_error_issues", "ingest_web_vitals"} {
		var cnt int64
		if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+tbl+" WHERE website_id = $1", siteA.ID).Scan(&cnt); err != nil {
			t.Fatal(err)
		}
		if cnt != 0 {
			t.Fatalf("expected %s cleared for siteA after reset, got %d", tbl, cnt)
		}
	}
	var siteBEvents int64
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingest_website_events WHERE website_id = $1", siteB.ID).Scan(&siteBEvents)
	if siteBEvents != 1 {
		t.Fatalf("expected siteB events untouched after siteA reset, got %d", siteBEvents)
	}

	// === 场景 6：四层冷热数据保留 GC、永久总 PV/UV 基线折叠、全部时间与公开总计端点 ===
	// 为 siteB 开启公开分享，以验证公开 /api/share/:slug/totals 端点与跨域隔离。
	shareBRec := doAuthedJSON(t, e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteB.ID), jwtTok, map[string]any{"enabled": true})
	if shareBRec.Code != http.StatusOK {
		t.Fatalf("enable share for siteB expected 200, got %d: %s", shareBRec.Code, shareBRec.Body.String())
	}
	var sharedSiteB websitedomain.Website
	_ = json.Unmarshal(shareBRec.Body.Bytes(), &sharedSiteB)
	if sharedSiteB.ShareID == "" {
		t.Fatal("expected non-empty share_id for siteB")
	}

	oldAt := now.AddDate(0, 0, -45).Truncate(time.Hour).Add(10 * time.Minute)
	freshAt := now.AddDate(0, 0, -2).Truncate(time.Hour).Add(10 * time.Minute)
	oldVisitStay := idgen.MustNewV7()
	oldVisitBounce := idgen.MustNewV7()
	freshVisit := idgen.MustNewV7()

	// 经批水位写入 45 天前 3 条事件（2 次访问：1 次停留 40s 的双 PV 访问 + 1 次单 PV 跳出访问）与 2 天前 1 条事件，随后推进 Rollup。
	var oldBatchID, freshBatchID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO ingest_batch_watermark (website_id, event_count, min_created_at, max_created_at)
		VALUES ($1, 3, $2, $3) RETURNING batch_id
	`, siteB.ID, oldAt, oldAt.Add(40*time.Second)).Scan(&oldBatchID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO ingest_batch_watermark (website_id, event_count, min_created_at, max_created_at)
		VALUES ($1, 1, $2, $2) RETURNING batch_id
	`, siteB.ID, freshAt).Scan(&freshBatchID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO ingest_website_events (
			event_id, website_id, session_id, session_seq, visit_id, event_type, url_path, batch_id, created_at
		) VALUES
			($1, $2, $3, 10, $4, 1, '/old-a', $5, $6),
			($7, $2, $3, 10, $4, 1, '/old-b', $5, $8),
			($9, $2, $10, 11, $11, 1, '/old-bounce', $5, $6),
			($12, $2, $13, 12, $14, 1, '/fresh', $15, $16)
	`, idgen.MustNewV7(), siteB.ID, idgen.MustNewV7(), oldVisitStay, oldBatchID, oldAt,
		idgen.MustNewV7(), oldAt.Add(40*time.Second),
		idgen.MustNewV7(), idgen.MustNewV7(), oldVisitBounce,
		idgen.MustNewV7(), idgen.MustNewV7(), freshVisit, freshBatchID, freshAt); err != nil {
		t.Fatal(err)
	}
	if _, err := advUC.Handle(ctx, 50); err != nil {
		t.Fatalf("rollup advance for siteB historical events failed: %v", err)
	}

	// 1) 记录清理前的站点开站累计总计基线（应含早先 1 条 + 45 天前 3 条 + 2 天前 1 条 = 5 PV）。
	ltBeforeRec := doAuthedJSON(t, e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/lifetime", siteB.ID), jwtTok, nil)
	if ltBeforeRec.Code != http.StatusOK {
		t.Fatalf("lifetime before GC expected 200, got %d: %s", ltBeforeRec.Code, ltBeforeRec.Body.String())
	}
	var ltBefore overviewdomain.SiteLifetimeTotals
	_ = json.Unmarshal(ltBeforeRec.Body.Bytes(), &ltBefore)
	if ltBefore.Pageviews != 5 || ltBefore.Visits < 4 || ltBefore.TotalDurationSec != 40 {
		t.Fatalf("unexpected 6-metric lifetime before GC: %+v", ltBefore)
	}

	// 2) Dry-Run 预览：明细保留 30 天、日汇总永久保留（0）。
	retentionPurger := fxapp.NewRetentionPurgerAdapter(txMgr, evRepo, teleRepo, vitRepo, rollRepo)
	policyKeepDaily := settingsdomain.BuildRetentionPolicy(settingsdomain.RuntimeSettings{
		DefaultDataRetentionDays:   30,
		SummaryDataRetentionDays:   0,
		HourlySummaryRetentionDays: 730,
	}, now)
	preview, err := retentionPurger.PreviewRetentionPurge(ctx, policyKeepDaily)
	if err != nil {
		t.Fatalf("retention preview failed: %v", err)
	}
	if preview.EventsToDelete < 3 || preview.DailyRowsToFold != 0 || preview.DailyRowsPreserved < 2 {
		t.Fatalf("unexpected dry-run preview: %+v", preview)
	}

	// 3) 执行第一轮分层 GC（明细 30 天，日汇总永久保留）：仅清理 45 天前原始明细，完整保留日汇总与 6 项总计。
	retentionSrc := func() settingsdomain.RuntimeSettings {
		cfg := settingsdomain.DefaultRuntimeSettings()
		cfg.DefaultDataRetentionDays = 30
		cfg.SummaryDataRetentionDays = 0
		return cfg
	}
	gcWorker := settingsworker.NewRetentionGCWorker(retentionSrc, retentionPurger, time.Second, time.Hour)
	gcRep, err := gcWorker.RunOnce(ctx, now)
	if err != nil {
		t.Fatalf("retention gc RunOnce failed: %v", err)
	}
	if gcRep.EventsDeleted < 3 || gcRep.DailyRowsFolded != 0 {
		t.Fatalf("expected >=3 expired events deleted and 0 daily rows folded, got %+v", gcRep)
	}

	// 验证旧明细已清理、新明细保留。
	var oldLeft, freshLeft int64
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingest_website_events WHERE website_id = $1 AND url_path LIKE '/old%'", siteB.ID).Scan(&oldLeft)
	_ = pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingest_website_events WHERE website_id = $1 AND url_path = '/fresh'", siteB.ID).Scan(&freshLeft)
	if oldLeft != 0 || freshLeft != 1 {
		t.Fatalf("expected oldLeft=0 freshLeft=1, got old=%d fresh=%d", oldLeft, freshLeft)
	}

	// 验证清理明细后：range=all 与 /lifetime 与公开 /api/share/:slug/totals 仍返回 100% 一致的 6 项累计总指标，且标明 detail_coverage=partial。
	allStatsRec := doAuthedJSON(t, e, http.MethodGet, fmt.Sprintf("/v1/analytics/overview/me/%s/stats?range=all", siteB.ID), jwtTok, nil)
	if allStatsRec.Code != http.StatusOK {
		t.Fatalf("all-time stats expected 200, got %d: %s", allStatsRec.Code, allStatsRec.Body.String())
	}
	var allStats overviewdomain.OverviewStats
	_ = json.Unmarshal(allStatsRec.Body.Bytes(), &allStats)
	if allStats.Pageviews != ltBefore.Pageviews || allStats.Visitors != ltBefore.Visitors ||
		allStats.Visits != ltBefore.Visits || allStats.Bounces != ltBefore.Bounces ||
		allStats.TotalDurationSec != ltBefore.TotalDurationSec {
		t.Fatalf("all-time stats drifted after detail purge: before=%+v after=%+v", ltBefore, allStats)
	}
	if allStats.DetailCoverage != "partial" || allStats.DetailAvailableSince == nil {
		t.Fatalf("expected detail_coverage=partial after old detail purge, got %+v", allStats)
	}

	// 4) 开启日汇总保留上限（30 天）再跑一轮 GC：验证超期日行先原子折叠进 analytics_site_archive_totals 再删除，总 PV/精确总 UV/6 项指标仍 100% 守恒。
	foldPolicy := settingsdomain.BuildRetentionPolicy(settingsdomain.RuntimeSettings{
		DefaultDataRetentionDays:   30,
		SummaryDataRetentionDays:   30,
		HourlySummaryRetentionDays: 30,
	}, now)
	foldRep, err := retentionPurger.RunRetentionPurge(ctx, foldPolicy)
	if err != nil {
		t.Fatalf("fold retention gc failed: %v", err)
	}
	if foldRep.DailyRowsFolded < 1 {
		t.Fatalf("expected >=1 expired daily row folded into archive totals, got %+v", foldRep)
	}

	// 验证公开只读 /api/share/:slug/totals 跨域头与折叠后总指标完全一致。
	totalsReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/share/%s/totals", sharedSiteB.ShareID), nil)
	totalsReq.Header.Set("Origin", "https://blog.external.example")
	totalsRec := httptest.NewRecorder()
	e.ServeHTTP(totalsRec, totalsReq)
	if totalsRec.Code != http.StatusOK {
		t.Fatalf("public share totals expected 200, got %d: %s", totalsRec.Code, totalsRec.Body.String())
	}
	if gotACAO := totalsRec.Header().Get("Access-Control-Allow-Origin"); gotACAO != "*" {
		t.Fatalf("expected public share totals ACAO=*, got %q", gotACAO)
	}
	var pubTotals overviewdomain.SharedTotalsResult
	_ = json.Unmarshal(totalsRec.Body.Bytes(), &pubTotals)
	if pubTotals.Lifetime.Pageviews != ltBefore.Pageviews || pubTotals.Lifetime.Visitors != ltBefore.Visitors ||
		pubTotals.Lifetime.Visits != ltBefore.Visits || pubTotals.Lifetime.Bounces != ltBefore.Bounces ||
		pubTotals.Lifetime.TotalDurationSec != ltBefore.TotalDurationSec || pubTotals.Lifetime.ArchivedBefore == "" {
		t.Fatalf("public lifetime totals drifted after daily fold: before=%+v after=%+v", ltBefore, pubTotals.Lifetime)
	}
}

func doAuthedJSON(
	t *testing.T,
	handler http.Handler,
	method, path, bearer string,
	payload any,
) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, body)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
