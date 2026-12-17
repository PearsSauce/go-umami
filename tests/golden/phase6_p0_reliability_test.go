package golden_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventworker "umami-go/internal/ingest/event/interfaces/worker"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	settingsdomain "umami-go/internal/platform/settings/domain"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

func openP0TestSchema(t *testing.T, prefix string) (*pgxpool.Pool, *database.PoolManager, func()) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 P0 test: %v", err)
	}
	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		t.Skipf("skip PG18 P0 test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()%1_000_000_000)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create schema %s: %v", schema, err)
	}

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatal(err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, execErr := conn.Exec(ctx, "SET search_path TO "+schema)
		return execErr
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatal(err)
	}

	if _, err := database.RunEmbeddedMigrations(ctx, pool, fxapp.OrderedSeatMigrations()); err != nil {
		pool.Close()
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatalf("run migrations: %v", err)
	}

	cleanup := func() {
		pool.Close()
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	}
	return pool, database.NewPoolManager(pool, pool), cleanup
}

func seedP0UserAndSite(t *testing.T, ctx context.Context, txMgr database.TransactionManager, uRepo *userrepo.UserRepo, wRepo *websiterepo.WebsiteRepo, username, domain, tz string) (uuid.UUID, uuid.UUID) {
	t.Helper()
	uid := uuid.New()
	sid := uuid.New()
	now := time.Now().UTC()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		if err := uRepo.Create(txCtx, userdomain.User{
			ID:           uid,
			Username:     username,
			PasswordHash: "stub",
			Role:         userdomain.RoleAdmin,
			CreatedAt:    now,
			UpdatedAt:    now,
		}); err != nil {
			return err
		}
		site, err := websitedomain.NewWebsite(sid, uid, nil, username+"-site", domain, tz, now)
		if err != nil {
			return err
		}
		return wRepo.Create(txCtx, site)
	}); err != nil {
		t.Fatalf("seed user/site: %v", err)
	}
	return uid, sid
}

// TestP0WALReplayIdempotencyAndNetWatermarkPG18 实库验证：
// 1. WAL 非空且未达半容量时进程重启会重放已提交事件；
// 2. 库侧暂存表 CopyFrom + ON CONFLICT DO NOTHING 幂等落库绝不因主键冲突卡死泳道 1；
// 3. 水位表按真实净新增更新 event_count 并清理 0 净新增空批次，汇总 PV/UV 零重复计入。
func TestP0WALReplayIdempotencyAndNetWatermarkPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_wal_idem")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()
	tRepo := teamrepo.NewTeamRepo()

	uid, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "wal_owner", "wal.example.com", "UTC")

	walPath := filepath.Join(t.TempDir(), "lane1.wal")
	wal1, err := eventwal.Open(walPath, 64<<10)
	if err != nil {
		t.Fatalf("open wal1: %v", err)
	}

	ts := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	saltPeriod := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	makeEv := func(urlPath string, sess uuid.UUID) eventdomain.NormalizedEvent {
		return eventdomain.NormalizedEvent{
			EventID:    uuid.New(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  sess,
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    urlPath,
			CreatedAt:  ts,
		}
	}

	s1, s2, s3 := uuid.New(), uuid.New(), uuid.New()
	ev1 := makeEv("/p1", s1)
	ev2 := makeEv("/p2", s2)
	ev3 := makeEv("/p3", s3)
	if err := wal1.Append(ev1, ev2, ev3); err != nil {
		t.Fatalf("append wal1: %v", err)
	}

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(wRepo))
	flusher1 := eventworker.NewFlusher(wal1, flushUC, 2, time.Second)

	// 首次仅刷前 2 条，留 1 条在队列中，WAL 文件因非空且未超半容量不会被截断。
	n1, err := flusher1.FlushOnce(ctx)
	if err != nil || n1 != 2 {
		t.Fatalf("first flush expected 2, got n=%d err=%v", n1, err)
	}
	if err := wal1.Close(); err != nil {
		t.Fatal(err)
	}

	// 模拟崩溃重启：重新打开 WAL 会恢复全部 3 条帧（含已提交的 ev1, ev2）。
	wal2, err := eventwal.Open(walPath, 64<<10)
	if err != nil {
		t.Fatalf("reopen wal2: %v", err)
	}
	defer func() { _ = wal2.Close() }()
	if wal2.PendingCount() != 3 {
		t.Fatalf("expected 3 replayed frames after restart, got %d", wal2.PendingCount())
	}

	flusher2 := eventworker.NewFlusher(wal2, flushUC, 10, time.Second)
	n2, err := flusher2.FlushOnce(ctx)
	if err != nil {
		t.Fatalf("replayed flush must succeed idempotently, got err=%v", err)
	}
	if n2 != 1 {
		t.Fatalf("expected net 1 new event inserted on replay, got %d", n2)
	}

	// 再次全量重放已落库的 3 条事件：净新增必须为 0 且不得生成空水位行。
	n3, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{ev1, ev2, ev3})
	if err != nil || n3 != 0 {
		t.Fatalf("pure duplicate replay expected 0 net inserts, got n=%d err=%v", n3, err)
	}

	var wmCount, wmSum int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(event_count), 0) FROM ingest_batch_watermark WHERE website_id = $1`, siteID).Scan(&wmCount, &wmSum); err != nil {
		t.Fatal(err)
	}
	if wmCount != 2 || wmSum != 3 {
		t.Fatalf("expected 2 non-empty watermarks summing to 3, got count=%d sum=%d", wmCount, wmSum)
	}

	advanceUC := rollupcmd.NewAdvanceWatermarks(txMgr, fxapp.NewIngestBatchSourceAdapter(evRepo), fxapp.NewWebsiteTimezoneAdapter(wRepo), rRepo)
	advRes, err := advanceUC.Handle(ctx, 50)
	if err != nil || advRes.BatchesProcessed != 2 || advRes.EventsAggregated != 3 {
		t.Fatalf("unexpected rollup result: %+v err=%v", advRes, err)
	}

	ovUC := overviewquery.NewGetOverview(txMgr, txMgr, fxapp.NewWebsiteAccessAdapter(wRepo, tRepo), oRepo)
	ovRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    uid,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		End:            time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("overview query: %v", err)
	}
	if ovRes.Stats.Pageviews != 3 || ovRes.Stats.Visitors != 3 {
		t.Fatalf("expected exact PV=3 UV=3 after replay, got PV=%d UV=%d", ovRes.Stats.Pageviews, ovRes.Stats.Visitors)
	}
}

// TestP0RetentionBackfillWatermarkGatePG18 实库验证：
// 当待回填日行数超过单轮回填上限时，回填完成水位闸门必须阻断误删尚未回填日的原始事件，
// 全部回填完成后才放行明细清理，且 6 项核心指标无损保留。
func TestP0RetentionBackfillWatermarkGatePG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_ret_gate")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	tRepo := telerepo.NewTelemetryRepo()
	vRepo := vitalsrepo.NewVitalsRepo()

	_, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "ret_owner", "ret.example.com", "UTC")

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	advanceUC := rollupcmd.NewAdvanceWatermarks(txMgr, fxapp.NewIngestBatchSourceAdapter(evRepo), fxapp.NewWebsiteTimezoneAdapter(wRepo), rRepo)

	// 制造 4 个历史自然日（距今 400~397 天）的原始事件并完成汇总。
	baseDay := time.Date(2025, 11, 1, 12, 0, 0, 0, time.UTC)
	var batch []eventdomain.NormalizedEvent
	for d := 0; d < 4; d++ {
		evAt := baseDay.AddDate(0, 0, d)
		visitID := uuid.New()
		sessID := uuid.New()
		batch = append(batch,
			eventdomain.NormalizedEvent{
				EventID:    uuid.New(),
				WebsiteID:  siteID,
				SaltPeriod: time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
				SessionID:  sessID,
				VisitID:    visitID,
				EventType:  eventdomain.EventTypePageview,
				URLPath:    "/a",
				CreatedAt:  evAt,
			},
			eventdomain.NormalizedEvent{
				EventID:    uuid.New(),
				WebsiteID:  siteID,
				SaltPeriod: time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
				SessionID:  sessID,
				VisitID:    visitID,
				EventType:  eventdomain.EventTypePageview,
				URLPath:    "/b",
				CreatedAt:  evAt.Add(30 * time.Second),
			},
		)
	}
	if _, err := flushUC.Handle(ctx, batch); err != nil {
		t.Fatalf("flush legacy events: %v", err)
	}
	if _, err := advanceUC.Handle(ctx, 50); err != nil {
		t.Fatalf("advance watermarks: %v", err)
	}

	// 将 4 个历史日行重置为存量未回填状态（visits=0, visit_stats_backfilled=FALSE）。
	if _, err := pool.Exec(ctx, `
		UPDATE analytics_site_tz_uv_daily
		SET visits = 0, bounces = 0, total_duration_sec = 0, visit_stats_backfilled = FALSE
		WHERE website_id = $1
	`, siteID); err != nil {
		t.Fatalf("simulate legacy daily rows: %v", err)
	}

	purger := fxapp.NewRetentionPurgerAdapter(txMgr, evRepo, tRepo, vRepo, rRepo)
	fxapp.WithRetentionBackfillLimit(purger, 2)

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cfg := settingsdomain.DefaultRuntimeSettings()
	cfg.DefaultDataRetentionDays = 30
	policy := settingsdomain.BuildRetentionPolicy(cfg, now)

	// 第 1 轮 GC：仅回填前 2 天，剩余 2 天仍待回填 -> 回填水位闸门必须截断删除，保护后 2 天原始事件不被误删。
	rep1, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("run retention round 1: %v", err)
	}
	if rep1.BackfilledDailyRows != 2 || !rep1.BackfillWatermarkCap || !rep1.HasMore {
		t.Fatalf("expected round 1 backfilled=2, BackfillWatermarkCap=true, HasMore=true; got %+v", rep1)
	}
	var remainingDay34 int64
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM ingest_website_events
		WHERE website_id = $1 AND created_at >= $2
	`, siteID, time.Date(2025, 11, 3, 0, 0, 0, 0, time.UTC)).Scan(&remainingDay34); err != nil {
		t.Fatal(err)
	}
	if remainingDay34 != 4 {
		t.Fatalf("day 3 & 4 raw events must NOT be deleted before backfill completes, got %d remaining", remainingDay34)
	}

	// 第 2 轮 GC：回填完剩余 2 天后闸门释放，所有过期原始事件被清理，4 天日汇总均保有精确 visits=1, dur=30。
	rep2, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("run retention round 2: %v", err)
	}
	if rep2.BackfilledDailyRows != 2 || rep2.BackfillWatermarkCap {
		t.Fatalf("expected round 2 backfilled=2, BackfillWatermarkCap=false; got %+v", rep2)
	}
	var leftEvents int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_website_events WHERE website_id = $1`, siteID).Scan(&leftEvents); err != nil {
		t.Fatal(err)
	}
	if leftEvents != 0 {
		t.Fatalf("expected all expired events deleted after backfill finished, got %d", leftEvents)
	}
	var totalVisits, totalDur int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(visits),0), COALESCE(SUM(total_duration_sec),0) FROM analytics_site_tz_uv_daily WHERE website_id = $1`, siteID).Scan(&totalVisits, &totalDur); err != nil {
		t.Fatal(err)
	}
	if totalVisits != 4 || totalDur != 120 {
		t.Fatalf("expected lossless daily stats visits=4 dur=120, got visits=%d dur=%d", totalVisits, totalDur)
	}
}

// TestP0SoftDeletedWebsiteAndResetLifecycleIsolationPG18 实库验证：
// 1. 混合未汇总批次中包含已软删除站点时，汇总器跳过该站但标记其水位已处理，绝不阻塞同轮正常站点；
// 2. 站点 ResetWebsite 后，WAL 中残留的早于 reset_at 的旧事件批刷时被静默过滤，不会污染已重置站点。
func TestP0SoftDeletedWebsiteAndResetLifecycleIsolationPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_soft_del")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	tRepo := teamrepo.NewTeamRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	tlRepo := telerepo.NewTelemetryRepo()
	vRepo := vitalsrepo.NewVitalsRepo()

	uid, siteA := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "iso_owner", "a.example.com", "UTC")
	siteB := uuid.New()
	siteC := uuid.New()
	now := time.Now().UTC()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		sb, _ := websitedomain.NewWebsite(siteB, uid, nil, "site-b", "b.example.com", "UTC", now)
		sc, _ := websitedomain.NewWebsite(siteC, uid, nil, "site-c", "c.example.com", "UTC", now)
		if err := wRepo.Create(txCtx, sb); err != nil {
			return err
		}
		return wRepo.Create(txCtx, sc)
	}); err != nil {
		t.Fatal(err)
	}

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(wRepo))
	evTime := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	saltPeriod := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	if _, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{
		{
			EventID: uuid.New(), WebsiteID: siteA, SaltPeriod: saltPeriod,
			SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/a", CreatedAt: evTime,
		},
		{
			EventID: uuid.New(), WebsiteID: siteB, SaltPeriod: saltPeriod,
			SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/b", CreatedAt: evTime,
		},
	}); err != nil {
		t.Fatalf("flush mixed sites: %v", err)
	}

	// 在汇总运行前软删除 Site B。
	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	delUC := websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm)
	if err := delUC.Handle(ctx, websitecmd.DeleteWebsiteInput{UserID: uid, WebsiteID: siteB, AsAdmin: true}); err != nil {
		t.Fatalf("soft delete site B: %v", err)
	}

	advanceUC := rollupcmd.NewAdvanceWatermarks(txMgr, fxapp.NewIngestBatchSourceAdapter(evRepo), fxapp.NewWebsiteTimezoneAdapter(wRepo), rRepo)
	res, err := advanceUC.Handle(ctx, 50)
	if err != nil {
		t.Fatalf("advance watermarks must not fail when one site is soft-deleted: %v", err)
	}
	if res.BatchesProcessed != 2 || res.EventsAggregated != 1 {
		t.Fatalf("expected 2 batches processed (A+B) and 1 event aggregated (only A), got %+v", res)
	}

	// 再次执行汇总确认无遗留未处理批次（杜绝死循环重试）。
	res2, err := advanceUC.Handle(ctx, 50)
	if err != nil || res2.BatchesProcessed != 0 {
		t.Fatalf("expected 0 remaining unprocessed batches, got %+v err=%v", res2, err)
	}
	var siteAPV int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(pageviews),0) FROM analytics_site_tz_uv_daily WHERE website_id = $1`, siteA).Scan(&siteAPV); err != nil {
		t.Fatal(err)
	}
	if siteAPV != 1 {
		t.Fatalf("expected Site A PV=1, got %d", siteAPV)
	}

	// 验证 ResetWebsite 后残留 WAL 旧事件在批刷阶段即被过滤。
	purger := fxapp.NewWebsiteDataPurgerAdapter(evRepo, tlRepo, vRepo, rRepo)
	resetUC := websitecmd.NewResetWebsite(txMgr, wRepo, teamPerm, purger)
	if _, err := resetUC.Handle(ctx, websitecmd.ResetWebsiteInput{UserID: uid, WebsiteID: siteC, AsAdmin: true}); err != nil {
		t.Fatalf("reset site C: %v", err)
	}
	staleEv := eventdomain.NormalizedEvent{
		EventID: uuid.New(), WebsiteID: siteC, SaltPeriod: saltPeriod,
		SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/stale",
		CreatedAt: time.Now().UTC().Add(-10 * time.Minute),
	}
	copied, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{staleEv})
	if err != nil || copied != 0 {
		t.Fatalf("stale pre-reset WAL event must be dropped, got copied=%d err=%v", copied, err)
	}
}

// TestP0DimHourlyEventsAndCompleteCoverageRoutingPG18 实库验证：
// 1. 单维筛选（含 event_name）命中 analytics_dim_uv_hourly 时返回精确非零 Events 与 UV，与原表误差 = 0；
// 2. 维表清理推进 dim_complete_since 后，查询 120 天前 7 天单维窗口不再误命中空维表归零，自动回落原表；
// 3. 公开分享页与控制台共用同一套 ResolveOverviewRoute 判据。
func TestP0DimHourlyEventsAndCompleteCoverageRoutingPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_dim_cov")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	tRepo := teamrepo.NewTeamRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()
	tlRepo := telerepo.NewTelemetryRepo()
	vRepo := vitalsrepo.NewVitalsRepo()

	uid, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "dim_owner", "dim.example.com", "UTC")
	shareUC := websitecmd.NewUpdateShare(txMgr, wRepo, fxapp.NewWebsiteTeamPermissionAdapter(tRepo))
	sharedSite, err := shareUC.Handle(ctx, websitecmd.UpdateShareInput{UserID: uid, WebsiteID: siteID, Enabled: true, AsAdmin: true})
	if err != nil {
		t.Fatalf("enable share: %v", err)
	}

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	recentAt := time.Date(2026, 12, 12, 10, 15, 0, 0, time.UTC)
	oldAt := time.Date(2026, 8, 15, 10, 15, 0, 0, time.UTC) // 距 now > 90d，但 < 365d（原表保留，维表清理）

	sRecent1, sRecent2, sOld := uuid.New(), uuid.New(), uuid.New()
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	if _, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{
		{
			EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			SessionID: sRecent1, VisitID: uuid.New(), EventType: eventdomain.EventTypeCustom,
			URLPath: "/signup", Country: "US", EventName: "signup", CreatedAt: recentAt,
		},
		{
			EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			SessionID: sRecent2, VisitID: uuid.New(), EventType: eventdomain.EventTypeCustom,
			URLPath: "/signup", Country: "US", EventName: "signup", CreatedAt: recentAt.Add(5 * time.Minute),
		},
		{
			EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
			SessionID: sOld, VisitID: uuid.New(), EventType: eventdomain.EventTypePageview,
			URLPath: "/legacy", Country: "US", CreatedAt: oldAt,
		},
		{
			EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
			SessionID: sOld, VisitID: uuid.New(), EventType: eventdomain.EventTypeCustom,
			URLPath: "/legacy", Country: "US", EventName: "download", CreatedAt: oldAt.Add(time.Minute),
		},
	}); err != nil {
		t.Fatalf("flush dim events: %v", err)
	}

	advanceUC := rollupcmd.NewAdvanceWatermarks(txMgr, fxapp.NewIngestBatchSourceAdapter(evRepo), fxapp.NewWebsiteTimezoneAdapter(wRepo), rRepo)
	if _, err := advanceUC.Handle(ctx, 50); err != nil {
		t.Fatalf("advance watermarks: %v", err)
	}

	ovUC := overviewquery.NewGetOverview(txMgr, txMgr, fxapp.NewWebsiteAccessAdapter(wRepo, tRepo), oRepo)
	sharedUC := overviewquery.NewGetSharedOverview(txMgr, txMgr, fxapp.NewShareSiteAccessAdapter(wRepo), oRepo)

	// 1. 近窗单维 event_name=signup 命中 analytics_dim_uv_hourly，Events 必须为精确值 2、Visitors=2。
	recentRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    uid,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		End:            time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC),
		Filters:        []overviewdomain.FilterClause{{Column: "event_name", Op: overviewdomain.OpEq, Value: "signup"}},
	})
	if err != nil {
		t.Fatalf("recent single-dim overview: %v", err)
	}
	if recentRes.Stats.RouteUsed != overviewdomain.RouteUTCHourlySplice {
		t.Fatalf("expected recent single-dim to hit utc_hourly_splice, got %s", recentRes.Stats.RouteUsed)
	}
	if recentRes.Stats.Events != 2 || recentRes.Stats.Visitors != 2 {
		t.Fatalf("expected exact Events=2 Visitors=2 from dim_uv_hourly, got Events=%d Visitors=%d", recentRes.Stats.Events, recentRes.Stats.Visitors)
	}

	// 2. 运行留存 GC（明细保留 365 天，维表按 90 天清理并推进 dim_complete_since）。
	purger := fxapp.NewRetentionPurgerAdapter(txMgr, evRepo, tlRepo, vRepo, rRepo)
	cfg := settingsdomain.DefaultRuntimeSettings()
	cfg.DefaultDataRetentionDays = 365
	rep, err := purger.RunRetentionPurge(ctx, settingsdomain.BuildRetentionPolicy(cfg, now))
	if err != nil {
		t.Fatalf("run retention gc: %v", err)
	}
	if rep.DimRowsDeleted == 0 {
		t.Fatalf("expected old dim rows (>90d) to be deleted, got 0")
	}

	// 3. 查询 120 天前的 7 天窗口（跨度 <= 90d），单维 country=US 必须因 dim_complete_since 回落原表而非归零。
	oldStart := time.Date(2026, 8, 14, 0, 0, 0, 0, time.UTC)
	oldEnd := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	oldRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    uid,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          oldStart,
		End:            oldEnd,
		Filters:        []overviewdomain.FilterClause{{Column: "country", Op: overviewdomain.OpEq, Value: "US"}},
	})
	if err != nil {
		t.Fatalf("old single-dim overview: %v", err)
	}
	if oldRes.Stats.RouteUsed != overviewdomain.RouteHypercoreExact {
		t.Fatalf("expected fallback to hypercore_exact for purged dim range, got %s", oldRes.Stats.RouteUsed)
	}
	if oldRes.Stats.Pageviews != 1 || oldRes.Stats.Events != 1 || oldRes.Stats.Visitors != 1 {
		t.Fatalf("expected exact historical PV=1 Events=1 Visitors=1, got %+v", oldRes.Stats)
	}

	// 4. 公开分享页查同一历史区间 + country=US，必须共用同一路由判据返回一致结果。
	shRes, err := sharedUC.Handle(ctx, overviewquery.GetSharedOverviewInput{
		ShareID:        sharedSite.ShareID,
		ViewerTimezone: "UTC",
		Start:          oldStart,
		End:            oldEnd,
		Now:            now,
		Filters:        []overviewdomain.FilterClause{{Column: "country", Op: overviewdomain.OpEq, Value: "US"}},
	})
	if err != nil {
		t.Fatalf("shared old single-dim overview: %v", err)
	}
	if shRes.Stats.RouteUsed != overviewdomain.RouteHypercoreExact || shRes.Stats.Pageviews != 1 || shRes.Stats.Events != 1 || shRes.Stats.Visitors != 1 {
		t.Fatalf("shared overview must match console exact route & stats, got %+v", shRes.Stats)
	}

	// 5. 模拟升级前存量维表（dim_events_complete_since 晚于查询起始时间）：近窗单维查询必须安全回落原表。
	if _, err := pool.Exec(ctx, `
		UPDATE analytics_rollup_coverage
		SET dim_events_complete_since = $1
		WHERE id = 1
	`, time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	fallbackRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    uid,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		End:            time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC),
		Filters:        []overviewdomain.FilterClause{{Column: "event_name", Op: overviewdomain.OpEq, Value: "signup"}},
	})
	if err != nil {
		t.Fatalf("pre-migration fallback overview: %v", err)
	}
	if fallbackRes.Stats.RouteUsed != overviewdomain.RouteHypercoreExact || fallbackRes.Stats.Events != 2 || fallbackRes.Stats.Visitors != 2 {
		t.Fatalf("expected hypercore_exact fallback with Events=2 Visitors=2, got %+v", fallbackRes.Stats)
	}
}
