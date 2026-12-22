package golden_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventdb "umami-go/internal/ingest/event/infrastructure/repository/db"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	settingsdomain "umami-go/internal/platform/settings/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

type historyFixture struct {
	pool      *pgxpool.Pool
	tx        *database.PoolManager
	uid, site uuid.UUID
	events    *eventrepo.EventRepo
	rollups   *rolluprepo.RollupRepo
	flush     *eventcmd.FlushEvents
	advance   *rollupcmd.AdvanceWatermarks
	overview  *overviewquery.GetOverview
	share     *overviewquery.GetSharedOverview
	purge     settingsdomain.RetentionPurger
}

func newHistoryFixture(t *testing.T, zone string) *historyFixture {
	t.Helper()
	pool, tx, cleanup := openP0TestSchema(t, "p7_history")
	t.Cleanup(cleanup)
	return historyFixtureWithPool(t, pool, tx, zone)
}

func historyFixtureWithPool(t *testing.T, pool *pgxpool.Pool, tx *database.PoolManager, zone string) *historyFixture {
	t.Helper()
	ctx := t.Context()
	sites := websiterepo.NewWebsiteRepo()
	uid, site := seedP0UserAndSite(t, ctx, tx, userrepo.NewUserRepo(), sites, "history", "history.example", zone)
	if err := database.RunTx(ctx, tx, func(c context.Context) error {
		_, err := sites.SetShareID(c, site, uid, "history-test", time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ev, r, o := eventrepo.NewEventRepo(), rolluprepo.NewRollupRepo(), overviewrepo.NewOverviewRepo()
	return &historyFixture{pool: pool, tx: tx, uid: uid, site: site, events: ev, rollups: r,
		flush:    eventcmd.NewFlushEvents(tx, ev),
		advance:  rollupcmd.NewAdvanceWatermarks(tx, fxapp.NewIngestBatchSourceAdapter(ev), fxapp.NewWebsiteTimezoneAdapter(sites), r),
		overview: overviewquery.NewGetOverview(tx, tx, fxapp.NewWebsiteAccessAdapter(sites, teamrepo.NewTeamRepo()), o),
		share:    overviewquery.NewGetSharedOverview(tx, tx, fxapp.NewShareSiteAccessAdapter(sites), o),
		purge:    fxapp.NewRetentionPurgerAdapter(tx, ev, telerepo.NewTelemetryRepo(), vitalsrepo.NewVitalsRepo(), r)}
}

func (f *historyFixture) add(t *testing.T, at time.Time, sess uuid.UUID) {
	t.Helper()
	e := eventdomain.NormalizedEvent{EventID: uuid.New(), WebsiteID: f.site, CreatedAt: at.UTC(), EventType: eventdomain.EventTypePageview,
		SessionID: sess, VisitID: eventdomain.DeriveVisitID(sess, at.UTC()), SaltPeriod: time.Date(at.UTC().Year(), at.UTC().Month(), 1, 0, 0, 0, 0, time.UTC),
		URLPath: "/history", Country: "IN", City: "Pune"}
	if n, err := f.flush.Handle(t.Context(), []eventdomain.NormalizedEvent{e}); err != nil || n != 1 {
		t.Fatalf("flush count=%d err=%v", n, err)
	}
}

func (f *historyFixture) roll(t *testing.T) {
	t.Helper()
	if res, err := f.advance.Handle(t.Context(), 50); err != nil || res.EventsAggregated == 0 {
		t.Fatalf("rollup %+v err=%v", res, err)
	}
}

func (f *historyFixture) checkTotals(t *testing.T, pv int64, uv uint64) {
	t.Helper()
	o, err := f.overview.Handle(t.Context(), overviewquery.GetOverviewInput{PrincipalID: f.uid, WebsiteID: f.site, AllTime: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.share.Handle(t.Context(), overviewquery.GetSharedOverviewInput{ShareID: "history-test", AllTime: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, stats := range []overviewdomain.OverviewStats{o.Stats, s.Stats} {
		if stats.Pageviews != pv || stats.Visitors != uv {
			t.Fatalf("want PV=%d UV=%d, got %+v", pv, uv, stats)
		}
	}
}

func historyPolicy(cutoff time.Time) settingsdomain.RetentionPolicy {
	cfg := settingsdomain.DefaultRuntimeSettings()
	cfg.DefaultDataRetentionDays = 7
	return settingsdomain.BuildRetentionPolicy(cfg, cutoff.UTC().AddDate(0, 0, 7))
}

func TestPhase7LocalDaysAfterPurgePG18(t *testing.T) {
	for _, zone := range []string{"Asia/Kolkata", "Asia/Kathmandu", "Asia/Shanghai", "America/New_York"} {
		t.Run(zone, func(t *testing.T) {
			f := newHistoryFixture(t, zone)
			loc, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			midnight := time.Date(2026, 3, 9, 0, 0, 0, 0, loc)
			sess := uuid.New()
			f.add(t, midnight.Add(time.Minute), sess)
			f.roll(t)
			f.add(t, midnight.Add(-time.Minute), sess)
			f.roll(t)
			f.checkTotals(t, 2, 1)
			var n, vis, bounces, dur int
			if err := f.pool.QueryRow(t.Context(), `SELECT COUNT(*), SUM(visits), SUM(bounces), SUM(total_duration_sec) FROM analytics_site_tz_uv_daily WHERE website_id=$1 AND pageviews=1`, f.site).Scan(&n, &vis, &bounces, &dur); err != nil {
				t.Fatal(err)
			}
			if n != 2 {
				t.Fatalf("expected 2 local days, got %d", n)
			}
			if zone == "Asia/Kolkata" || zone == "Asia/Kathmandu" {
				if vis != 1 || bounces != 0 || dur != 120 {
					t.Fatalf("cross-midnight visit stats: %d/%d/%d", vis, bounces, dur)
				}
			}
			f.add(t, midnight.Add(2*time.Minute), uuid.New())
			f.roll(t)
			f.checkTotals(t, 3, 2)
			rep, err := f.purge.RunRetentionPurge(t.Context(), historyPolicy(midnight.AddDate(0, 0, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if rep.EventsDeleted != 3 {
				t.Fatalf("purge: %+v", rep)
			}
			f.checkTotals(t, 3, 2)
			o, err := f.overview.Handle(t.Context(), overviewquery.GetOverviewInput{PrincipalID: f.uid, WebsiteID: f.site, Start: midnight.AddDate(0, 0, -1), End: midnight.AddDate(0, 0, 1)})
			if err != nil || o.Stats.Pageviews != 3 || o.Stats.Visitors != 2 || o.Stats.RouteUsed != overviewdomain.RouteSiteTZBitmap || len(o.Series) != 2 {
				t.Fatalf("local range %+v err=%v", o, err)
			}
		})
	}
}

func TestPhase7MidnightVisitPG18(t *testing.T) {
	f := newHistoryFixture(t, "Asia/Kolkata")
	ctx := t.Context()
	// 18:30 UTC 是当地午夜，前后各一分钟的事件属于同一访次。
	start := time.Date(2026, 3, 8, 18, 30, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	sess := uuid.New()
	f.add(t, start.Add(time.Minute), sess)
	f.roll(t)
	f.add(t, start.Add(-time.Minute), sess)
	f.roll(t)
	check := func() {
		t.Helper()
		out, err := f.overview.Handle(ctx, overviewquery.GetOverviewInput{
			PrincipalID: f.uid, WebsiteID: f.site, Start: start, End: end, IncludeVisitStats: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		shared, err := f.share.Handle(ctx, overviewquery.GetSharedOverviewInput{ShareID: "history-test", Start: start, End: end})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range []overviewdomain.OverviewStats{out.Stats, shared.Stats} {
			if st.Pageviews != 1 || st.Visitors != 1 || st.Visits != 0 || st.Bounces != 0 || st.TotalDurationSec != 0 {
				t.Fatalf("continued visit counted twice: %+v", st)
			}
		}
	}
	check()
	// 模拟旧站尚未生成日行，且访次摘要已过期。
	if _, err := f.pool.Exec(ctx, `DELETE FROM analytics_site_tz_uv_daily;
       DELETE FROM analytics_visit_summary;`); err != nil {
		t.Fatal(err)
	}
	f.scheduleDailyBackfill(t)
	if _, err := f.purge.RunRetentionPurge(ctx, historyPolicy(end)); err != nil {
		t.Fatal(err)
	}
	check()
	var visits, duration int64
	if err := f.pool.QueryRow(ctx, "SELECT SUM(visits), SUM(total_duration_sec) FROM analytics_site_tz_uv_daily").Scan(&visits, &duration); err != nil || visits != 1 || duration != 120 {
		t.Fatalf("backfill visits=%d duration=%d err=%v", visits, duration, err)
	}
}

func (f *historyFixture) scheduleDailyBackfill(t *testing.T) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO analytics_daily_backfill (website_id) VALUES ($1)", f.site); err != nil {
		t.Fatal(err)
	}
}

func TestPhase7LostHistoryPG18(t *testing.T) {
	for _, keepDaily := range []bool{false, true} {
		name := "hourly-only"
		if keepDaily {
			name = "preserve-more-complete-day"
		}
		t.Run(name, func(t *testing.T) {
			f := newHistoryFixture(t, "Asia/Kathmandu")
			ctx := t.Context()
			day := time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC)
			f.add(t, day, uuid.New())
			f.add(t, day.Add(2*time.Hour), uuid.New())
			f.roll(t)
			if keepDaily {
				if _, err := f.pool.Exec(ctx, "DELETE FROM ingest_website_events WHERE created_at < $1", day.Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
			} else if _, err := f.pool.Exec(ctx, "DELETE FROM ingest_website_events; DELETE FROM analytics_site_tz_uv_daily"); err != nil {
				t.Fatal(err)
			}
			f.scheduleDailyBackfill(t)
			policy := historyPolicy(day.AddDate(0, 0, 30))
			pre, err := f.purge.PreviewRetentionPurge(ctx, policy)
			if err != nil || !pre.BackfillWatermarkCap || pre.EffectiveDetailCutoff.After(day) {
				t.Fatalf("preview %+v err=%v", pre, err)
			}
			if _, err := f.purge.RunRetentionPurge(ctx, policy); err != nil {
				t.Fatal(err)
			}
			out, err := f.overview.Handle(ctx, overviewquery.GetOverviewInput{PrincipalID: f.uid, WebsiteID: f.site, AllTime: true})
			if err != nil {
				t.Fatal(err)
			}
			share, err := f.share.Handle(ctx, overviewquery.GetSharedOverviewInput{ShareID: "history-test", AllTime: true})
			if err != nil {
				t.Fatal(err)
			}
			if !out.Stats.HistoryGap || !share.Stats.HistoryGap || share.Lifetime == nil || !share.Lifetime.HistoryGap {
				t.Fatalf("history gap missing: %+v / %+v", out.Stats, share)
			}
			if keepDaily {
				f.checkTotals(t, 2, 2)
			}
		})
	}
}

func TestPhase7UpgradeBackfillPG18(t *testing.T) {
	f := newHistoryFixture(t, "Asia/Kathmandu")
	ctx := t.Context()
	day := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	f.add(t, day, uuid.New())
	f.add(t, day.AddDate(0, 0, 3), uuid.New())
	f.roll(t)
	// 仅在隔离 schema 恢复旧版缺少日行的状态，重跑新增迁移以验证存量登记。
	if _, err := f.pool.Exec(ctx, `DELETE FROM analytics_site_tz_uv_daily;
 DROP TABLE analytics_daily_backfill;
 DELETE FROM schema_migrations WHERE version IN ('analytics.rollup/006_daily_backfill.sql','analytics.rollup/007_backfill_queued_at.sql')`); err != nil {
		t.Fatal(err)
	}
	if n, err := database.RunEmbeddedMigrations(ctx, f.pool, fxapp.OrderedSeatMigrations()); err != nil || n != 2 {
		t.Fatalf("upgrade: %d %v", n, err)
	}
	fxapp.WithRetentionBackfillLimit(f.purge, 1)
	policy := historyPolicy(day.AddDate(0, 0, 30))
	pre, err := f.purge.PreviewRetentionPurge(ctx, policy)
	if err != nil || pre.EventsToDelete != 0 || pre.UnprocessedWatermarkCap || !pre.BackfillWatermarkCap {
		t.Fatalf("preview %+v err=%v", pre, err)
	}
	f.add(t, day.Add(time.Minute), uuid.New())
	rep, err := f.purge.RunRetentionPurge(ctx, policy)
	if err != nil || !rep.HasMore || !rep.BackfillWatermarkCap || rep.BackfilledDailyRows != 1 || rep.EventsDeleted != 0 {
		t.Fatalf("paused %+v err=%v", rep, err)
	}
	f.checkTotals(t, 3, 3)
	f.roll(t)
	f.add(t, day.AddDate(0, 0, 3).Add(time.Minute), uuid.New())
	f.roll(t)
	fxapp.WithRetentionBackfillLimit(f.purge, 10)
	rep, err = f.purge.RunRetentionPurge(ctx, policy)
	if err != nil || rep.HasMore || rep.BackfilledDailyRows != 1 || rep.EventsDeleted != 4 {
		t.Fatalf("resumed %+v err=%v", rep, err)
	}
	f.checkTotals(t, 4, 4)
	rep, err = f.purge.RunRetentionPurge(ctx, policy)
	if err != nil || rep.BackfilledDailyRows != 0 || rep.EventsDeleted != 0 {
		t.Fatalf("repeat %+v err=%v", rep, err)
	}
	f.checkTotals(t, 4, 4)
}

func TestPhase7CoverageCommitAndResetPG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	ctx := t.Context()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, h := range []int{9, 10, 15} {
		f.add(t, start.Add(time.Duration(h)*time.Hour), uuid.New())
	}
	f.roll(t)
	cutoff := start.Add(12*time.Hour + 30*time.Minute)
	rollback := errors.New("test rollback")
	doBatch := func(c context.Context) error {
		n, err := f.events.PurgeExpiredWebsiteEventsBatch(c, cutoff, 1)
		if err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("deleted=%d", n)
		}
		return nil
	}
	if err := database.RunTx(ctx, f.tx, func(c context.Context) error {
		if err := doBatch(c); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	overflow := false
	check := func(from, to time.Time, want string) {
		t.Helper()
		filter := []overviewdomain.FilterClause{{Column: "city", Op: overviewdomain.OpEq, Value: "Pune"}}
		out, err := f.overview.Handle(ctx, overviewquery.GetOverviewInput{PrincipalID: f.uid, WebsiteID: f.site, Start: from, End: to, Filters: filter})
		if err != nil {
			t.Fatal(err)
		}
		share, err := f.share.Handle(ctx, overviewquery.GetSharedOverviewInput{ShareID: "history-test", Start: from, End: to, Filters: filter})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range []overviewdomain.OverviewStats{out.Stats, share.Stats} {
			if overflow && (st.RouteUsed != overviewdomain.RouteHypercoreExact || st.Pageviews != 1 || st.Visitors != 1) {
				t.Fatalf("overflow must use remaining detail: %+v", st)
			}
			if st.DetailCoverage != want {
				t.Fatalf("want %s: %+v", want, st)
			}
		}
	}
	end := start.AddDate(0, 0, 1)
	check(start, end, "full")
	if err := database.RunTx(ctx, f.tx, doBatch); err != nil {
		t.Fatal(err)
	}
	check(start, end, "partial")
	check(start.Add(10*time.Hour), end, "full")
	if err := database.RunTx(ctx, f.tx, doBatch); err != nil {
		t.Fatal(err)
	}
	var boundary time.Time
	if err := f.pool.QueryRow(ctx, "SELECT detail_complete_since FROM ingest_event_coverage WHERE website_id=$1", f.site).Scan(&boundary); err != nil || !boundary.Equal(cutoff) {
		t.Fatalf("boundary %v, err=%v", boundary, err)
	}
	check(start, cutoff, "summary_only")
	check(cutoff, end, "full")
	check(start, end, "partial")
	f.checkTotals(t, 3, 3)
	if _, err := f.pool.Exec(ctx, "INSERT INTO analytics_dim_hourly_overflow (website_id, utc_hour, dim_type) VALUES ($1,$2,10)", f.site, start.Add(15*time.Hour)); err != nil {
		t.Fatal(err)
	}
	overflow = true
	check(start, end, "partial")
	overflow = false
	if err := database.RunTx(ctx, f.tx, func(c context.Context) error {
		if _, err := f.rollups.PurgeWebsiteRollups(c, f.site); err != nil {
			return err
		}
		_, err := f.events.PurgeWebsiteEvents(c, f.site)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check(start, end, "full")
}

// 无需扩展即可验证整块回收前的站点统计、等待尾批以及同事务回滚。
// 真正的 drop_chunks 由启用 TimescaleDB 的环境运行跨日清理用例覆盖。
func TestPhase7ChunkCoverageAccountingPG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	ctx := t.Context()
	end := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	last := end.Add(-time.Hour)
	f.add(t, last.Add(-time.Hour), uuid.New())
	f.add(t, last, uuid.New())
	f.add(t, end.Add(time.Hour), uuid.New())
	f.roll(t)
	for _, tc := range []struct{ cutoff, want time.Time }{
		{end.Add(30 * time.Minute), end.Add(30 * time.Minute)},
		{end.Add(90 * time.Minute), last.Add(time.Microsecond)},
	} {
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n, err := eventdb.New(tx).MarkExpiredChunkCoverage(ctx, eventdb.MarkExpiredChunkCoverageParams{ChunkEnd: end, Cutoff: tc.cutoff})
		if err != nil || n != 2 {
			_ = tx.Rollback(ctx)
			t.Fatalf("affected rows=%d err=%v", n, err)
		}
		var got time.Time
		err = tx.QueryRow(ctx, "SELECT detail_complete_since FROM ingest_event_coverage WHERE website_id=$1", f.site).Scan(&got)
		if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
			t.Fatal(rollbackErr)
		}
		if err != nil || !got.Equal(tc.want) {
			t.Fatalf("boundary=%s want=%s err=%v", got, tc.want, err)
		}
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingest_event_coverage").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rollback left %d coverage rows, err=%v", count, err)
	}
}
