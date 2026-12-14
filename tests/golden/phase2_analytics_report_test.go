package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	reporthttp "umami-go/internal/analytics/report/interfaces/http"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamcmd "umami-go/internal/iam/team/application/command"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase2AnalyticsReportFunnelRetentionAttributionPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 analytics.report test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 analytics.report test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p2_report_%d", time.Now().UnixNano()%1_000_000)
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
	repRepo := reportrepo.NewReportRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("report-k1")
	if err != nil {
		t.Fatal(err)
	}
	verifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(verifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	reportAccess := fxapp.NewReportWebsiteAccessAdapter(wRepo, tRepo)
	reporthttp.NewHandler(
		reportquery.NewRunFunnel(txMgr, txMgr, reportAccess, repRepo),
		reportquery.NewRunRetention(txMgr, txMgr, reportAccess, repRepo),
		reportquery.NewRunAttribution(txMgr, txMgr, reportAccess, repRepo),
		authMW,
	).RegisterRoutes(e)

	// 1. 建立 owner、team-view-only 成员与 outsider，并创建团队归属站点（主时区 Asia/Shanghai）。
	passHash, err := hasher.Hash("ReportPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerID, viewerID, outsiderID := uuid.New(), uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: ownerID, Username: "rep_owner", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: viewerID, Username: "rep_viewer", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
			{ID: outsiderID, Username: "rep_outsider", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	createTeamUC := teamcmd.NewCreateTeam(txMgr, tRepo)
	teamView, err := createTeamUC.Handle(ctx, teamcmd.CreateTeamInput{ActorID: ownerID, Name: "BI Team"})
	if err != nil {
		t.Fatal(err)
	}
	manageMembersUC := teamcmd.NewManageMembers(txMgr, tRepo, fxapp.NewTeamUserDirectoryAdapter(uRepo))
	if _, err := manageMembersUC.AddByUsername(ctx, teamcmd.AddMemberInput{
		ActorID: ownerID, TeamID: teamView.ID, Username: "rep_viewer", Role: string(teamdomain.RoleViewOnly),
	}); err != nil {
		t.Fatal(err)
	}

	createSiteUC := websitecmd.NewCreateWebsite(txMgr, wRepo, fxapp.NewWebsiteTeamPermissionAdapter(tRepo))
	site, err := createSiteUC.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID:         ownerID,
		TeamID:         &teamView.ID,
		Name:           "Report Prod",
		Domain:         "report.example.com",
		ReportTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}

	ownerTok, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "rep_owner", Password: "ReportPass2026!"})
	if err != nil {
		t.Fatal(err)
	}
	viewerTok, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "rep_viewer", Password: "ReportPass2026!"})
	if err != nil {
		t.Fatal(err)
	}
	outsiderTok, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "rep_outsider", Password: "ReportPass2026!"})
	if err != nil {
		t.Fatal(err)
	}

	// 2. 注入跨越 2026-03-08 美国夏令时换时日的 5 位访客多日行为、漏斗路径与跨窗归因触点，并推进 Rollup。
	saltPeriod := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	v1, v2, v3, v4, v5 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	events := []eventdomain.NormalizedEvent{
		// v1: 窗前 3 天从 github.com / utm=launch 来访；3/8 02:00 UTC 在 30m 内走完 / -> /pricing -> cta_signup（末触点 google.com / utm=ads）；3/9 与 3/10 复访。
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 1, URLPath: "/blog", ReferrerDomain: "github.com", UTMSource: "launch", CreatedAt: time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 1, URLPath: "/", ReferrerDomain: "google.com", UTMSource: "ads", CreatedAt: time.Date(2026, 3, 8, 2, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", CreatedAt: time.Date(2026, 3, 8, 2, 15, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 2, URLPath: "/pricing", EventName: "cta_signup", CreatedAt: time.Date(2026, 3, 8, 2, 25, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 1, URLPath: "/docs", CreatedAt: time.Date(2026, 3, 9, 5, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v1, VisitID: uuid.New(), EventType: 1, URLPath: "/docs", CreatedAt: time.Date(2026, 3, 10, 5, 0, 0, 0, time.UTC)},

		// v2: 3/8 06:30 UTC 走完 / -> /pricing（无第 3 步）；3/9 未复访，3/10 复访。
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v2, VisitID: uuid.New(), EventType: 1, URLPath: "/", ReferrerDomain: "news.ycombinator.com", UTMSource: "hn", CreatedAt: time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v2, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", CreatedAt: time.Date(2026, 3, 8, 6, 45, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v2, VisitID: uuid.New(), EventType: 1, URLPath: "/home", CreatedAt: time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)},

		// v3: 3/8 18:15 UTC（上海 3/9 02:15、纽约 3/8 14:15、加尔各答 3/8 23:45）先 / 后 90m 才 /pricing（超过 60m 漏斗窗），但完成了无来源 cta_signup -> (direct)。
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v3, VisitID: uuid.New(), EventType: 1, URLPath: "/", CreatedAt: time.Date(2026, 3, 8, 18, 15, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v3, VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", CreatedAt: time.Date(2026, 3, 8, 19, 45, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v3, VisitID: uuid.New(), EventType: 2, URLPath: "/pricing", EventName: "cta_signup", CreatedAt: time.Date(2026, 3, 8, 19, 50, 0, 0, time.UTC)},

		// v4: 3/9 10:00 UTC 首次来访，3/10 10:00 UTC 复访。
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v4, VisitID: uuid.New(), EventType: 1, URLPath: "/features", CreatedAt: time.Date(2026, 3, 9, 10, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v4, VisitID: uuid.New(), EventType: 1, URLPath: "/features", CreatedAt: time.Date(2026, 3, 10, 10, 0, 0, 0, time.UTC)},

		// v5: 3/10 08:00 UTC 首次来访。
		{EventID: uuid.New(), WebsiteID: site.ID, SaltPeriod: saltPeriod, SessionID: v5, VisitID: uuid.New(), EventType: 1, URLPath: "/blog", CreatedAt: time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)},
	}

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	if _, err := flushUC.Handle(ctx, events); err != nil {
		t.Fatal(err)
	}
	advanceUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rRepo,
	)
	if _, err := rollupworker.NewRunner(advanceUC, time.Second, 50).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// 查询窗口对齐上海 2026-03-08 00:00 至 2026-03-11 00:00。
	winStart := "2026-03-07T16:00:00Z"
	winEnd := "2026-03-10T16:00:00Z"

	// 3. 漏斗黄金测试（60m 窗口：v1/v2/v3 触发 / -> v1/v2 在 60m 内到 /pricing，v3 超时被剔除 -> 仅 v1 触发 cta_signup）。
	funnelBody := fmt.Sprintf(`{
		"start_at":"%s",
		"end_at":"%s",
		"window_minutes":60,
		"steps":[
			{"type":"path","value":"/"},
			{"type":"path","value":"/pricing"},
			{"type":"event","value":"cta_signup"}
		]
	}`, winStart, winEnd)
	funnelRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/analytics/report/me/%s/funnel", site.ID), funnelBody, viewerTok.AccessToken)
	if funnelRec.Code != http.StatusOK {
		t.Fatalf("funnel for team-view-only failed: %d %s", funnelRec.Code, funnelRec.Body.String())
	}
	var funnelOut reportdomain.FunnelResult
	if err := json.Unmarshal(funnelRec.Body.Bytes(), &funnelOut); err != nil {
		t.Fatal(err)
	}
	if len(funnelOut.Steps) != 3 ||
		funnelOut.Steps[0].Visitors != 3 ||
		funnelOut.Steps[1].Visitors != 2 ||
		funnelOut.Steps[2].Visitors != 1 {
		t.Fatalf("unexpected funnel counts: %+v", funnelOut.Steps)
	}

	// 4. 三时区 100% 精确窗口留存黄金对账：逐格与原生 PostgreSQL SQL 精确真值比对（误差 = 0）。
	tzCases := []struct {
		tz        string
		wantRoute reportdomain.RetentionRoute
	}{
		{"Asia/Shanghai", reportdomain.RetentionRouteSiteTZBitmap},
		{"America/New_York", reportdomain.RetentionRouteUTCHourlySplice},
		{"Asia/Kolkata", reportdomain.RetentionRouteHypercoreExact},
	}
	for _, tc := range tzCases {
		retPath := fmt.Sprintf("/v1/analytics/report/me/%s/retention?tz=%s&start_at=%s&end_at=%s&max_days=7", site.ID, tc.tz, winStart, winEnd)
		retRec := doJSON(e, http.MethodGet, retPath, "", ownerTok.AccessToken)
		if retRec.Code != http.StatusOK {
			t.Fatalf("retention (%s) failed: %d %s", tc.tz, retRec.Code, retRec.Body.String())
		}
		var retOut reportdomain.RetentionResult
		if err := json.Unmarshal(retRec.Body.Bytes(), &retOut); err != nil {
			t.Fatal(err)
		}
		if retOut.RouteUsed != tc.wantRoute {
			t.Fatalf("retention tz=%s expected route %s, got %s", tc.tz, tc.wantRoute, retOut.RouteUsed)
		}
		assertRetentionMatchesRawSQL(t, ctx, pool, site.ID, tc.tz, winStart, winEnd, retOut)
	}

	// 5. 归因黄金测试：first_touch 归因至窗前 3 天的 github.com，last_touch 归因至窗内的 google.com，v3 归入 (direct)。
	firstBody := fmt.Sprintf(`{
		"start_at":"%s","end_at":"%s",
		"model":"first_touch","channel":"referrer_domain",
		"goal_type":"event","goal_value":"cta_signup","lookback_days":30
	}`, winStart, winEnd)
	firstRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/analytics/report/me/%s/attribution", site.ID), firstBody, viewerTok.AccessToken)
	if firstRec.Code != http.StatusOK {
		t.Fatalf("first_touch attribution failed: %d %s", firstRec.Code, firstRec.Body.String())
	}
	var firstOut reportdomain.AttributionResult
	if err := json.Unmarshal(firstRec.Body.Bytes(), &firstOut); err != nil {
		t.Fatal(err)
	}
	assertAttrCounts(t, "first_touch/referrer", firstOut, 2, map[string]int64{"github.com": 1, "(direct)": 1})

	lastBody := fmt.Sprintf(`{
		"start_at":"%s","end_at":"%s",
		"model":"last_touch","channel":"utm_source",
		"goal_type":"event","goal_value":"cta_signup","lookback_days":30
	}`, winStart, winEnd)
	lastRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/analytics/report/me/%s/attribution", site.ID), lastBody, ownerTok.AccessToken)
	if lastRec.Code != http.StatusOK {
		t.Fatalf("last_touch attribution failed: %d %s", lastRec.Code, lastRec.Body.String())
	}
	var lastOut reportdomain.AttributionResult
	if err := json.Unmarshal(lastRec.Body.Bytes(), &lastOut); err != nil {
		t.Fatal(err)
	}
	assertAttrCounts(t, "last_touch/utm_source", lastOut, 2, map[string]int64{"ads": 1, "(direct)": 1})

	// 6. 非成员 outsider 对三类高级报表端点均须返回 403 FORBIDDEN。
	if rec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/analytics/report/me/%s/funnel", site.ID), funnelBody, outsiderTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("outsider funnel expected 403, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/report/me/%s/retention?tz=Asia/Shanghai&start_at=%s&end_at=%s", site.ID, winStart, winEnd), "", outsiderTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("outsider retention expected 403, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/analytics/report/me/%s/attribution", site.ID), firstBody, outsiderTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("outsider attribution expected 403, got %d", rec.Code)
	}
}

func assertAttrCounts(t *testing.T, label string, got reportdomain.AttributionResult, wantTotal int64, want map[string]int64) {
	t.Helper()
	if got.TotalConversions != wantTotal {
		t.Fatalf("%s total mismatch: got=%d want=%d items=%+v", label, got.TotalConversions, wantTotal, got.Items)
	}
	gotMap := map[string]int64{}
	for _, it := range got.Items {
		gotMap[it.Channel] = it.Conversions
	}
	for ch, cnt := range want {
		if gotMap[ch] != cnt {
			t.Fatalf("%s channel %q mismatch: got=%d want=%d all=%+v", label, ch, gotMap[ch], cnt, got.Items)
		}
	}
}

func assertRetentionMatchesRawSQL(t *testing.T, ctx context.Context, pool *pgxpool.Pool, siteID uuid.UUID, tz, startRFC, endRFC string, got reportdomain.RetentionResult) {
	t.Helper()
	// 用原生 PostgreSQL 窗口首次活跃日 CTE 计算每格精确留存真值。
	rows, err := pool.Query(ctx, `
		WITH daily AS (
			SELECT DISTINCT
				session_seq,
				(created_at AT TIME ZONE $2)::date AS local_day
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $3::timestamptz
			  AND created_at < $4::timestamptz
		),
		cohorts AS (
			SELECT session_seq, MIN(local_day) AS cohort_day
			FROM daily
			GROUP BY session_seq
		)
		SELECT
			to_char(c.cohort_day, 'YYYY-MM-DD') AS cohort_date,
			(d.local_day - c.cohort_day)::int AS day_offset,
			COUNT(DISTINCT c.session_seq)::bigint AS visitors
		FROM cohorts c
		JOIN daily d ON d.session_seq = c.session_seq AND d.local_day >= c.cohort_day
		GROUP BY 1, 2
		ORDER BY 1 ASC, 2 ASC
	`, siteID, tz, startRFC, endRFC)
	if err != nil {
		t.Fatalf("retention ground-truth SQL (%s): %v", tz, err)
	}
	defer rows.Close()

	type key struct {
		date   string
		offset int
	}
	want := map[key]uint64{}
	for rows.Next() {
		var d string
		var off int
		var cnt uint64
		if err := rows.Scan(&d, &off, &cnt); err != nil {
			t.Fatal(err)
		}
		want[key{date: d, offset: off}] = cnt
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	for _, row := range got.Rows {
		wantSize := want[key{date: row.Date, offset: 0}]
		if row.CohortSize != wantSize {
			t.Fatalf("tz=%s date=%s cohort_size mismatch: got=%d want=%d", tz, row.Date, row.CohortSize, wantSize)
		}
		for _, cell := range row.Retention {
			w := want[key{date: row.Date, offset: cell.DayOffset}]
			if cell.Visitors != w {
				t.Fatalf("tz=%s date=%s D+%d mismatch: got=%d want=%d", tz, row.Date, cell.DayOffset, cell.Visitors, w)
			}
		}
	}
}
