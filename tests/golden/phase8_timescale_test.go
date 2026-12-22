package golden_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	eventdomain "umami-go/internal/ingest/event/domain"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

// 专用库必须已安装扩展。显式指定测试连接后，环境或扩展缺失均视为失败。
func openTimescaleTestSchema(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn, ok := os.LookupEnv("TEST_TIMESCALE_DATABASE_URL")
	if !ok {
		t.Skip("set TEST_TIMESCALE_DATABASE_URL to run TimescaleDB integration tests")
	}
	if strings.TrimSpace(dsn) == "" {
		t.Fatal("TEST_TIMESCALE_DATABASE_URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid TEST_TIMESCALE_DATABASE_URL")
	}
	schema := "p8_ts_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ident := pgx.Identifier{schema}.Sanitize()
	// 当前 schema 只承载本用例的数据，public 仅用于解析扩展函数。
	cfg.ConnConfig.RuntimeParams["search_path"] = ident + ", public"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "30s"
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var major int
	var version string
	if err := pool.QueryRow(ctx, `SELECT current_setting('server_version_num')::int / 10000, extversion
		FROM pg_extension WHERE extname='timescaledb'`).Scan(&major, &version); err != nil || major != 18 {
		t.Fatalf("expected PostgreSQL 18 with TimescaleDB, got PG %d, extension %q, err=%v", major, version, err)
	}
	t.Logf("PostgreSQL %d, TimescaleDB %s", major, version)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := pool.Exec(c, "DROP SCHEMA "+ident+" CASCADE"); err != nil {
			t.Errorf("cleanup TimescaleDB schema: %v", err)
		}
	})
	var current string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&current); err != nil || current != schema {
		t.Fatalf("unsafe test schema %q, expected %q, err=%v", current, schema, err)
	}
	return pool
}

// 同时校验时间列、分区间隔、压缩和调度状态，避免仅检测扩展存在即报告通过。
func checkTimescaleLayout(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		WITH expected(name, col, span, compressed) AS (VALUES
			('ingest_website_events', 'created_at', INTERVAL '1 day', TRUE),
			('ingest_web_vitals', 'created_at', INTERVAL '7 days', TRUE),
			('ingest_error_events', 'occurred_at', INTERVAL '7 days', TRUE),
			('analytics_dim_uv_hourly', 'utc_hour', INTERVAL '7 days', FALSE),
			('analytics_cagg_uv_hourly', 'utc_hour', INTERVAL '30 days', FALSE),
			('analytics_visit_summary', 'started_at', INTERVAL '7 days', FALSE)
		)
		SELECT e.name
		FROM expected e
		LEFT JOIN timescaledb_information.hypertables h
			ON h.hypertable_schema=current_schema() AND h.hypertable_name=e.name
		LEFT JOIN timescaledb_information.dimensions d
			ON d.hypertable_schema=current_schema() AND d.hypertable_name=e.name AND d.dimension_number=1
		WHERE h.num_dimensions IS DISTINCT FROM 1 OR h.compression_enabled IS DISTINCT FROM e.compressed
		   OR d.column_name IS DISTINCT FROM e.col OR d.time_interval IS DISTINCT FROM e.span
		   OR (SELECT count(*) FROM timescaledb_information.jobs j
			   WHERE j.hypertable_schema=current_schema() AND j.hypertable_name=e.name
			     AND j.proc_name IN ('policy_compression','policy_retention')) <> e.compressed::int
		   OR (e.compressed AND NOT EXISTS (
			   SELECT 1 FROM timescaledb_information.jobs j
			   WHERE j.hypertable_schema=current_schema() AND j.hypertable_name=e.name
			     AND j.proc_name='policy_compression' AND j.scheduled
			     AND (j.config->>'compress_after')::interval = INTERVAL '7 days'))
	`)
	if err != nil {
		t.Fatal(err)
	}
	if bad, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(bad) > 0 {
		t.Fatalf("incorrect hypertables or policies: %v, err=%v", bad, err)
	}
}

// 非整点时区强制查询明细，避免命中汇总位图掩盖压缩读错误。
func checkTimescaleReports(t *testing.T, f *historyFixture, start, end time.Time) {
	t.Helper()
	const tz = "Asia/Kolkata"
	ctx := t.Context()
	out, err := f.overview.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID: f.uid, WebsiteID: f.site, ViewerTimezone: tz, Start: start, End: end, IncludeVisitStats: true,
	})
	s := out.Stats
	if err != nil || s.RouteUsed != overviewdomain.RouteHypercoreExact || s.Pageviews != 5 || s.Visitors != 2 ||
		s.Visits != 4 || s.Bounces != 3 || s.TotalDurationSec != 300 {
		t.Fatalf("overview %+v err=%v", s, err)
	}
	access := fxapp.NewReportWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo())
	repo := reportrepo.NewReportRepo()
	funnel, err := reportquery.NewRunFunnel(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunFunnelInput{
		PrincipalID: f.uid, WebsiteID: f.site, Start: start, End: end, WindowMinutes: 10,
		Steps: []reportdomain.FunnelStep{{Type: reportdomain.StepTypePath, Value: "/history"}, {Type: reportdomain.StepTypePath, Value: "/done"}},
	})
	if err != nil || len(funnel.Steps) != 2 || funnel.Steps[0].Visitors != 2 || funnel.Steps[1].Visitors != 1 {
		t.Fatalf("funnel %+v err=%v", funnel, err)
	}
	ret, err := reportquery.NewRunRetention(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunRetentionInput{
		PrincipalID: f.uid, WebsiteID: f.site, ViewerTimezone: tz, Start: start, End: end, MaxDays: 12,
	})
	if err != nil || ret.RouteUsed != reportdomain.RetentionRouteHypercoreExact || len(ret.Rows) != 13 ||
		len(ret.Rows[0].Retention) != 13 || ret.Rows[0].Retention[12].Visitors != 1 || ret.Rows[12].CohortSize != 1 {
		t.Fatalf("retention %+v err=%v", ret, err)
	}
	assertRetentionMatchesRawSQL(t, ctx, f.pool, f.site, tz, start.Format(time.RFC3339), end.Format(time.RFC3339), ret)
}

// 真实压缩后重放相同批次。只有查询分片目录和实际计数，才能识别静默降级与重复写入。
func seedCompressedBatches(t *testing.T, f *historyFixture, day time.Time) {
	t.Helper()
	ctx := t.Context()
	old := day.AddDate(0, 0, -12)
	s1, s2 := uuid.New(), uuid.New()
	event := func(at time.Time, session uuid.UUID) eventdomain.NormalizedEvent {
		return eventdomain.NormalizedEvent{EventID: uuid.New(), WebsiteID: f.site, SessionID: session,
			VisitID: eventdomain.DeriveVisitID(session, at), CreatedAt: at, SaltPeriod: time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC),
			EventType: eventdomain.EventTypePageview, URLPath: "/history"}
	}
	events := []eventdomain.NormalizedEvent{
		event(old, s1), event(old.Add(5*time.Minute), s1),
		event(day.Add(9*time.Hour), s2), event(day.Add(10*time.Hour), s2),
		event(day.Add(12*time.Hour+30*time.Minute), s1),
	}
	events[1].URLPath = "/done"
	vitals := []vitalsdomain.VitalRecord{{ID: uuid.New(), WebsiteID: f.site, SessionID: s1, CreatedAt: old,
		MetricName: "LCP", Rating: "good", MetricValue: 200}}
	errs := []teledomain.ErrorRecord{{ID: uuid.New(), WebsiteID: f.site, SessionID: s1, OccurredAt: old,
		Fingerprint: "test", Name: "Error", Message: "sample", Metadata: []byte("{}")}}
	wRepo := websiterepo.NewWebsiteRepo()
	v := vitalscmd.NewFlushVitals(f.tx, vitalsrepo.NewVitalsRepo(), wRepo)
	e := telecmd.NewFlushTelemetry(f.tx, telerepo.NewTelemetryRepo(), wRepo)
	flush := func(multiplier int) {
		t.Helper()
		if n, err := f.flush.Handle(ctx, events); err != nil || n != int64(multiplier*len(events)) {
			t.Fatalf("event writes=%d err=%v", n, err)
		}
		if n, err := v.Handle(ctx, vitals); err != nil || n != multiplier {
			t.Fatalf("vitals writes=%d err=%v", n, err)
		}
		if n, err := e.Handle(ctx, errs); err != nil || n != multiplier {
			t.Fatalf("error writes=%d err=%v", n, err)
		}
	}
	flush(1)
	checkChunks := func(want int) {
		t.Helper()
		var total, compressed int
		err := f.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE is_compressed)
			FROM timescaledb_information.chunks WHERE hypertable_schema=current_schema()
			AND hypertable_name IN ('ingest_website_events','ingest_web_vitals','ingest_error_events')`).Scan(&total, &compressed)
		if err != nil || total != 4 || compressed != want {
			t.Fatalf("chunks total=%d compressed=%d want 4/%d err=%v", total, compressed, want, err)
		}
	}
	checkChunks(0)
	checkTimescaleReports(t, f, old, day.Add(13*time.Hour))
	if _, err := f.pool.Exec(ctx, `SELECT compress_chunk(format('%I.%I',chunk_schema,chunk_name)::regclass, if_not_compressed=>TRUE)
		FROM timescaledb_information.chunks
		WHERE hypertable_schema=current_schema() AND hypertable_name IN
		('ingest_website_events','ingest_web_vitals','ingest_error_events')`); err != nil {
		t.Fatal(err)
	}
	checkChunks(4)
	checkTimescaleReports(t, f, old, day.Add(13*time.Hour))
	flush(0)
	checkChunks(4)
	var samples, details, occurrences int
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM ingest_web_vitals),
		(SELECT count(*) FROM ingest_error_events), occurrences FROM ingest_error_issues WHERE website_id=$1`, f.site).
		Scan(&samples, &details, &occurrences); err != nil || samples != 1 || details != 1 || occurrences != 1 {
		t.Fatalf("compressed replay changed counts: %d/%d/%d, err=%v", samples, details, occurrences, err)
	}
}

func TestPhase8TimescaleCompressionAndRetention(t *testing.T) {
	pool := openTimescaleTestSchema(t)
	ctx := t.Context()
	seats := fxapp.OrderedSeatMigrations()
	if n, err := database.RunEmbeddedMigrations(ctx, pool, seats); err != nil || n == 0 {
		t.Fatalf("fresh install applied=%d err=%v", n, err)
	}
	if n, err := database.RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 0 {
		t.Fatalf("second install applied=%d err=%v", n, err)
	}
	checkTimescaleLayout(t, pool)
	f := historyFixtureWithPool(t, pool, database.NewPoolManager(pool, pool), "Asia/Kathmandu")
	// 用未来时间作为模拟清理基准，避免后台策略在压缩前的断言之前抢先执行。
	day := time.Date(time.Now().UTC().Year()+1, 2, 18, 0, 0, 0, 0, time.UTC)
	cutoff := day.Add(12*time.Hour + 30*time.Minute)
	seedCompressedBatches(t, f, day)
	check := func(wantRows, wantChunks int, wantBoundary time.Time) {
		t.Helper()
		var rows, chunks int
		var boundary *time.Time
		err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM ingest_website_events),
			(SELECT count(*) FROM timescaledb_information.chunks
			 WHERE hypertable_schema=current_schema() AND hypertable_name='ingest_website_events'),
			(SELECT detail_complete_since FROM ingest_event_coverage WHERE website_id=$1)`, f.site).
			Scan(&rows, &chunks, &boundary)
		if err != nil || rows != wantRows || chunks != wantChunks || (boundary == nil) != wantBoundary.IsZero() ||
			(boundary != nil && !boundary.Equal(wantBoundary)) {
			t.Fatalf("rows=%d chunks=%d boundary=%v, want %d/%d/%v err=%v", rows, chunks, boundary, wantRows, wantChunks, wantBoundary, err)
		}
	}
	purge := func(want int64, abort error) {
		t.Helper()
		var n int64
		err := database.RunTx(ctx, f.tx, func(c context.Context) error {
			var err error
			n, err = f.events.PurgeExpiredWebsiteEventsBatch(c, cutoff, 1)
			if err != nil {
				return err
			}
			return abort
		})
		if !errors.Is(err, abort) || n != want {
			t.Fatalf("deleted=%d want=%d err=%v", n, want, err)
		}
	}

	// 未汇总批次必须阻止整块回收与行级回收。
	purge(0, nil)
	check(5, 2, time.Time{})
	// 后台任务或并行升级事务会暂时压低 pg_snapshot_xmin，等待本批次进入安全水位。
	rollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		res, err := f.advance.Handle(rollCtx, 50)
		if err != nil || (res.BatchesProcessed > 0 && res.EventsAggregated != 5) {
			t.Fatalf("rollup %+v err=%v", res, err)
		}
		if res.EventsAggregated == 5 {
			break
		}
		select {
		case <-rollCtx.Done():
			t.Fatalf("timed out waiting for rollup: %+v", res)
		case <-time.After(50 * time.Millisecond):
		}
	}
	f.checkTotals(t, 5, 2)

	// 整块删除 2 条和边界分片删除 1 条必须随同覆盖记录一起回滚。
	purge(3, errors.New("force retention rollback"))
	check(5, 2, time.Time{})
	purge(3, nil)
	check(2, 1, day.Add(9*time.Hour+time.Microsecond))

	// 最后一批保留恰好落在截止瞬间的记录，之后再清理不能改变任何累计指标。
	rep, err := f.purge.RunRetentionPurge(ctx, historyPolicy(cutoff))
	if err != nil || rep.EventsDeleted != 1 {
		t.Fatalf("tail purge: %+v err=%v", rep, err)
	}
	check(1, 1, cutoff)
	var retained time.Time
	var aux int
	err = pool.QueryRow(ctx, `SELECT created_at, (SELECT count(*) FROM timescaledb_information.chunks
		WHERE hypertable_schema=current_schema() AND hypertable_name IN ('ingest_web_vitals','ingest_error_events'))
		FROM ingest_website_events`).Scan(&retained, &aux)
	if err != nil || !retained.Equal(cutoff) || aux != 0 {
		t.Fatalf("retained=%s aux chunks=%d err=%v", retained, aux, err)
	}
	purge(0, nil)
	check(1, 1, cutoff)
	f.checkTotals(t, 5, 2)
}
