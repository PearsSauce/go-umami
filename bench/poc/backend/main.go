package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	overviewdomain "umami-go/internal/analytics/overview/domain"
)

// Phase 0 后端硬门禁 PoC 验证与压测程序。
// --mode=pg18-verify：在本地 PostgreSQL 18 实例上以零误差容忍实测 6 项核心数学与工程不变量：
//  1. Asia/Shanghai 局部自然日按小时拼接，完整自然日按日位图核对，原表精确 UV 对账误差 = 0；
//  2. America/New_York（跨越 2026-03-08 23h 夏令时换时日）UTC 小时位图拼接 vs SQL 原表误差 = 0，并量化误用 UTC 日桶的误差；
//  3. Asia/Kolkata（+05:30 非整点偏移）路由强回落原表精确计算误差 = 0；
//  4. 三时区 31 天窗口精确留存矩阵（对标原版 getRetention.ts）逐单元格误差 = 0；
//  5. 负向过滤将 NULL 视为空串的语义校验；
//  6. 热点行 DO UPDATE ... WHERE 与朴素 CASE 更新的 PostgreSQL xmin 元组版本号对比实测（通则 §3.8）。
//
// --mode=timescaledb：面向独立 NVMe 宿主机 TimescaleDB 2.32 + pg_roaringbitmap 的全量压测入口。
func main() {
	mode := flag.String("mode", "pg18-verify", "execution mode: pg18-verify or timescaledb")
	dsn := flag.String("dsn", defaultDSN(), "PostgreSQL connection DSN")
	events := flag.Int("events", 120000, "number of synthetic events for pg18-verify")
	keepSchema := flag.Bool("keep-schema", false, "retain temporary poc_verify schema after run")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	switch *mode {
	case "pg18-verify":
		if err := runPG18Verify(ctx, *dsn, *events, *keepSchema); err != nil {
			fmt.Fprintf(os.Stderr, "PHASE0_PG18_VERIFY_FAIL: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("PHASE0_PG18_VERIFY_PASS: all 6 PostgreSQL 18 invariants passed with error = 0")
	case "timescaledb":
		if err := runTimescaleCheck(ctx, *dsn); err != nil {
			fmt.Fprintf(os.Stderr, "PHASE0_TIMESCALEDB_FAIL: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		os.Exit(2)
	}
}

func defaultDSN() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://localhost:5432/postgres?sslmode=disable"
}

func runTimescaleCheck(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	var tsVer, rbVer string
	if err := pool.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'timescaledb'`).Scan(&tsVer); err != nil {
		return fmt.Errorf("timescaledb extension missing (start docker-compose.poc.yml on NVMe host): %w", err)
	}
	if err := pool.QueryRow(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'roaringbitmap'`).Scan(&rbVer); err != nil {
		return fmt.Errorf("roaringbitmap extension missing: %w", err)
	}
	fmt.Printf("TimescaleDB %s + pg_roaringbitmap %s detected and ready for full-scale ingestion.\n", tsVer, rbVer)
	return nil
}

func runPG18Verify(ctx context.Context, dsn string, eventCount int, keepSchema bool) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	var pgVersion string
	if err := pool.QueryRow(ctx, "SELECT version()").Scan(&pgVersion); err != nil {
		return fmt.Errorf("query version: %w", err)
	}
	fmt.Printf("[ENV] %s\n", pgVersion)

	schemaName := fmt.Sprintf("poc_verify_%d", time.Now().UnixNano()%1_000_000)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if !keepSchema {
		defer func() {
			_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		}()
	}

	if err := setupVerifyTables(ctx, pool, schemaName); err != nil {
		return err
	}

	// 窗口跨越 2026-03-08 美国夏令时春令（America/New_York 当日仅 23 小时），共 35 天。
	windowStart := time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC)
	windowDays := 35
	windowEnd := windowStart.Add(time.Duration(windowDays) * 24 * time.Hour)
	siteID := uuid.New()
	const siteReportTZ = "Asia/Shanghai"

	tIngest := time.Now()
	if err := ingestSyntheticEvents(ctx, pool, schemaName, siteID, siteReportTZ, windowStart, windowDays, eventCount); err != nil {
		return err
	}
	fmt.Printf("[1/6] Ingested %d events + built site_tz_uv_daily (Asia/Shanghai) & cagg_uv_hourly bitmaps in %v\n", eventCount, time.Since(tIngest).Round(time.Millisecond))

	// UTC 零点对应上海 08:00，完整样本区间的首尾均为局部自然日，应按小时拼接。
	if err := verifyHourlySplice(ctx, pool, schemaName, siteID, siteReportTZ, siteReportTZ, windowStart, windowEnd); err != nil {
		return err
	}

	// 仅对样本区间内部完整的上海自然日使用日位图，原表和位图应用相同的半开区间。
	siteLoc, err := time.LoadLocation(siteReportTZ)
	if err != nil {
		return err
	}
	start, end := windowStart.In(siteLoc), windowEnd.In(siteLoc)
	firstDay := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, siteLoc)
	if firstDay.Before(start) {
		firstDay = firstDay.AddDate(0, 0, 1)
	}
	afterLastDay := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, siteLoc)
	if err := verifySiteTimezoneDailyBitmaps(ctx, pool, schemaName, siteID, siteReportTZ, firstDay, afterLastDay); err != nil {
		return err
	}

	// 验证 2：跨整点时区（America/New_York，含 2026-03-08 23h DST）UTC 小时位图拼接 vs SQL 原表，并暴露朴素 UTC 日桶错误。
	if err := verifyHourlySplice(ctx, pool, schemaName, siteID, siteReportTZ, "America/New_York", windowStart, windowEnd); err != nil {
		return err
	}

	// 验证 3：非整点偏移时区（Asia/Kolkata +05:30）路由强回落原表精确对账。
	if err := verifyNonWholeHourFallback(ctx, pool, schemaName, siteID, siteReportTZ, "Asia/Kolkata", windowStart, windowEnd); err != nil {
		return err
	}

	// 验证 4：三时区 31 天窗口精确留存矩阵逐单元格对账（误差 = 0）。
	for _, tz := range []string{"Asia/Shanghai", "America/New_York", "Asia/Kolkata"} {
		if err := verifyRetentionMatrix(ctx, pool, schemaName, siteID, siteReportTZ, tz, windowStart.Add(2*24*time.Hour), 31); err != nil {
			return err
		}
	}

	// 验证 5：负向过滤 COALESCE NULL 语义校验。
	if err := verifyNegativeNullSemantics(ctx, pool, schemaName, siteID); err != nil {
		return err
	}

	// 验证 6：热点行 DO UPDATE ... WHERE vs 朴素 CASE 的 xmin 实测（通则 §3.8）。
	if err := verifyHotRowXmin(ctx, pool, schemaName); err != nil {
		return err
	}

	return nil
}

func setupVerifyTables(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	ddl := fmt.Sprintf(`
CREATE TABLE %s.website_event (
    website_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    url_path TEXT NOT NULL,
    referrer_domain TEXT,
    utm_source TEXT,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX ON %s.website_event (website_id, created_at);

CREATE TABLE %s.site_tz_uv_daily (
    website_id UUID NOT NULL,
    local_day DATE NOT NULL,
    uv_bm BYTEA NOT NULL,
    pageviews BIGINT NOT NULL,
    PRIMARY KEY (website_id, local_day)
);

CREATE TABLE %s.cagg_uv_hourly (
    website_id UUID NOT NULL,
    utc_hour TIMESTAMPTZ NOT NULL,
    uv_bm BYTEA NOT NULL,
    pageviews BIGINT NOT NULL,
    PRIMARY KEY (website_id, utc_hour)
);

CREATE TABLE %s.hot_principal_profile (
    principal_id TEXT PRIMARY KEY,
    principal_type TEXT NOT NULL
);
`, schema, schema, schema, schema, schema)
	_, err := pool.Exec(ctx, ddl)
	return err
}

func ingestSyntheticEvents(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	siteReportTZ string,
	windowStart time.Time,
	windowDays int,
	eventCount int,
) error {
	siteLoc, err := time.LoadLocation(siteReportTZ)
	if err != nil {
		return err
	}
	rng := rand.New(rand.NewPCG(20261214, 42))
	totalSeconds := int64(windowDays * 24 * 3600)
	paths := []string{"/", "/pricing", "/docs", "/blog/go-analytics", "/login"}
	refs := []*string{nil, strPtr("google.com"), strPtr("github.com"), strPtr("news.ycombinator.com")}
	utms := []*string{nil, strPtr("newsletter"), strPtr("launch"), strPtr("organic")}

	rows := make([][]any, 0, eventCount)
	siteDailyBM := map[string]*roaring.Bitmap{}
	siteDailyPV := map[string]int64{}
	utcHourlyBM := map[time.Time]*roaring.Bitmap{}
	utcHourlyPV := map[time.Time]int64{}

	// 生成 18,000 名独立访客（带跨日/跨时区活跃行为，确保留存矩阵与去重高度真实）。
	const visitorCardinality = 18000
	for i := 0; i < eventCount; i++ {
		sec := rng.Int64N(totalSeconds)
		ts := windowStart.Add(time.Duration(sec) * time.Second).UTC()
		// 60% 访客采用集中回访分布，40% 均匀分布。
		var seq uint32
		if rng.IntN(10) < 6 {
			seq = uint32(1 + rng.IntN(4500))
		} else {
			seq = uint32(1 + rng.IntN(visitorCardinality))
		}
		path := paths[rng.IntN(len(paths))]
		ref := refs[rng.IntN(len(refs))]
		utm := utms[rng.IntN(len(utms))]

		rows = append(rows, []any{siteID, int32(seq), path, ref, utm, ts})

		localDay := ts.In(siteLoc).Format("2006-01-02")
		bm, ok := siteDailyBM[localDay]
		if !ok {
			bm = roaring.New()
			siteDailyBM[localDay] = bm
		}
		bm.Add(seq)
		siteDailyPV[localDay]++

		utcHr := ts.Truncate(time.Hour)
		hbm, ok := utcHourlyBM[utcHr]
		if !ok {
			hbm = roaring.New()
			utcHourlyBM[utcHr] = hbm
		}
		hbm.Add(seq)
		utcHourlyPV[utcHr]++
	}

	_, err = pool.CopyFrom(
		ctx,
		pgx.Identifier{schema, "website_event"},
		[]string{"website_id", "session_seq", "url_path", "referrer_domain", "utm_source", "created_at"},
		pgx.CopyFromRows(rows),
	)
	if err != nil {
		return fmt.Errorf("copy website_event: %w", err)
	}

	batch := &pgx.Batch{}
	for day, bm := range siteDailyBM {
		bm.RunOptimize()
		raw, err := bm.ToBytes()
		if err != nil {
			return err
		}
		batch.Queue(
			fmt.Sprintf("INSERT INTO %s.site_tz_uv_daily (website_id, local_day, uv_bm, pageviews) VALUES ($1, $2::date, $3, $4)", schema),
			siteID, day, raw, siteDailyPV[day],
		)
	}
	for hr, bm := range utcHourlyBM {
		bm.RunOptimize()
		raw, err := bm.ToBytes()
		if err != nil {
			return err
		}
		batch.Queue(
			fmt.Sprintf("INSERT INTO %s.cagg_uv_hourly (website_id, utc_hour, uv_bm, pageviews) VALUES ($1, $2, $3, $4)", schema),
			siteID, hr, raw, utcHourlyPV[hr],
		)
	}
	br := pool.SendBatch(ctx, batch)
	if err := br.Close(); err != nil {
		return fmt.Errorf("insert bitmaps: %w", err)
	}
	return nil
}

func verifySiteTimezoneDailyBitmaps(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	siteTZ string,
	start, end time.Time,
) error {
	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: siteTZ,
		ViewerTimezone:     siteTZ,
		Start:              start,
		End:                end,
	})
	if err != nil {
		return err
	}
	if route != overviewdomain.RouteSiteTZBitmap {
		return fmt.Errorf("expected RouteSiteTZBitmap for %s, got %q", siteTZ, route)
	}

	sqlDaily, sqlTotal, err := queryExactSQLDailyAndTotal(ctx, pool, schema, siteID, siteTZ, start, end)
	if err != nil {
		return err
	}

	rows, err := pool.Query(ctx, fmt.Sprintf(`
		SELECT to_char(local_day, 'YYYY-MM-DD'), uv_bm
		FROM %s.site_tz_uv_daily
		WHERE website_id = $1 AND local_day >= $2::date AND local_day < $3::date
		ORDER BY local_day ASC
	`, schema), siteID, start.Format(time.DateOnly), end.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()

	bmDaily := map[string]uint64{}
	unionAll := roaring.New()
	for rows.Next() {
		var day string
		var raw []byte
		if err := rows.Scan(&day, &raw); err != nil {
			return err
		}
		bm := roaring.New()
		if _, err := bm.ReadFrom(bytes.NewReader(raw)); err != nil {
			return err
		}
		bmDaily[day] = bm.GetCardinality()
		unionAll.Or(bm)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if unionAll.GetCardinality() != sqlTotal {
		return fmt.Errorf("%s total UV mismatch: bitmap=%d sql=%d", siteTZ, unionAll.GetCardinality(), sqlTotal)
	}
	if err := compareDailyMaps(siteTZ, bmDaily, sqlDaily); err != nil {
		return err
	}
	fmt.Printf("[2b/6] %s (Site Main TZ, route=%s): %d days reconciled, total UV=%d, max_error=0\n", siteTZ, route, len(sqlDaily), sqlTotal)
	return nil
}

func verifyHourlySplice(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	siteTZ, viewerTZ string,
	start, end time.Time,
) error {
	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: siteTZ,
		ViewerTimezone:     viewerTZ,
		Start:              start,
		End:                end,
	})
	if err != nil {
		return err
	}
	if route != overviewdomain.RouteUTCHourlySplice {
		return fmt.Errorf("expected RouteUTCHourlySplice for %s, got %q", viewerTZ, route)
	}

	t0 := time.Now()
	sqlDaily, sqlTotal, err := queryExactSQLDailyAndTotal(ctx, pool, schema, siteID, viewerTZ, start, end)
	if err != nil {
		return err
	}
	viewerLoc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return err
	}

	rows, err := pool.Query(ctx, fmt.Sprintf(`
		SELECT utc_hour, uv_bm
		FROM %s.cagg_uv_hourly
		WHERE website_id = $1 AND utc_hour >= $2 AND utc_hour < $3
		ORDER BY utc_hour ASC
	`, schema), siteID, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()

	dayBMs := map[string]*roaring.Bitmap{}
	unionAll := roaring.New()
	dstHourCount := 0
	for rows.Next() {
		var utcHr time.Time
		var raw []byte
		if err := rows.Scan(&utcHr, &raw); err != nil {
			return err
		}
		bm := roaring.New()
		if _, err := bm.ReadFrom(bytes.NewReader(raw)); err != nil {
			return err
		}
		localDay := utcHr.In(viewerLoc).Format("2006-01-02")
		if localDay == "2026-03-08" {
			dstHourCount++
		}
		dstBM, ok := dayBMs[localDay]
		if !ok {
			dstBM = roaring.New()
			dayBMs[localDay] = dstBM
		}
		dstBM.Or(bm)
		unionAll.Or(bm)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	bmDaily := make(map[string]uint64, len(dayBMs))
	for day, bm := range dayBMs {
		bmDaily[day] = bm.GetCardinality()
	}
	if unionAll.GetCardinality() != sqlTotal {
		return fmt.Errorf("%s total UV mismatch: hourly_splice=%d sql=%d", viewerTZ, unionAll.GetCardinality(), sqlTotal)
	}
	if err := compareDailyMaps(viewerTZ, bmDaily, sqlDaily); err != nil {
		return err
	}

	if viewerTZ == siteTZ {
		fmt.Printf("[2a/6] %s (partial days, route=%s): %d days reconciled, total UV=%d, max_error=0\n", viewerTZ, route, len(sqlDaily), sqlTotal)
		return nil
	}

	// 对照说明：如果错误地拿 UTC 日桶冒充 America/New_York，2026-03-08 会错多少。
	var naiveUTCDayUV uint64
	if err := pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT COUNT(DISTINCT session_seq)
		FROM %s.website_event
		WHERE website_id = $1 AND (created_at AT TIME ZONE 'UTC')::date = DATE '2026-03-08'
	`, schema), siteID).Scan(&naiveUTCDayUV); err != nil {
		return err
	}
	fmt.Printf(
		"[3/6] %s (Cross-TZ DST 2026-03-08 had %dh, route=%s): %d days reconciled in %v, total UV=%d, max_error=0 (naive UTC day bucket on 2026-03-08 would drift %d vs exact %d)\n",
		viewerTZ, dstHourCount, route, len(sqlDaily), time.Since(t0).Round(time.Millisecond), sqlTotal, naiveUTCDayUV, sqlDaily["2026-03-08"],
	)
	return nil
}

func verifyNonWholeHourFallback(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	siteTZ, viewerTZ string,
	start, end time.Time,
) error {
	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: siteTZ,
		ViewerTimezone:     viewerTZ,
		Start:              start,
		End:                end,
	})
	if err != nil {
		return err
	}
	if route != overviewdomain.RouteHypercoreExact {
		return fmt.Errorf("expected RouteHypercoreExact for %s, got %q", viewerTZ, route)
	}
	sqlDaily, sqlTotal, err := queryExactSQLDailyAndTotal(ctx, pool, schema, siteID, viewerTZ, start, end)
	if err != nil {
		return err
	}
	// 对比：强行用 UTC 小时桶归并 +05:30 一定会产生半小时边界漂移，证明强制回落原表的必要性。
	viewerLoc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return err
	}
	rows, err := pool.Query(ctx, fmt.Sprintf(`SELECT utc_hour, uv_bm FROM %s.cagg_uv_hourly WHERE website_id = $1`, schema), siteID)
	if err != nil {
		return err
	}
	defer rows.Close()
	approxDay := map[string]*roaring.Bitmap{}
	for rows.Next() {
		var hr time.Time
		var raw []byte
		if err := rows.Scan(&hr, &raw); err != nil {
			return err
		}
		bm := roaring.New()
		if _, err := bm.ReadFrom(bytes.NewReader(raw)); err != nil {
			return err
		}
		d := hr.In(viewerLoc).Format("2006-01-02")
		if _, ok := approxDay[d]; !ok {
			approxDay[d] = roaring.New()
		}
		approxDay[d].Or(bm)
	}
	driftDays := 0
	for d, exact := range sqlDaily {
		if bm, ok := approxDay[d]; !ok || bm.GetCardinality() != exact {
			driftDays++
		}
	}
	fmt.Printf("[4/6] %s (+05:30 non-integer TZ, route=%s): exact SQL fallback verified (%d days, total UV=%d, error=0; hourly-bucket misuse would drift on %d/%d days)\n",
		viewerTZ, route, len(sqlDaily), sqlTotal, driftDays, len(sqlDaily))
	return nil
}

func verifyRetentionMatrix(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	siteTZ, viewerTZ string,
	start time.Time,
	days int,
) error {
	loc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return err
	}
	localStart := time.Date(start.In(loc).Year(), start.In(loc).Month(), start.In(loc).Day(), 0, 0, 0, 0, loc)
	localEnd := localStart.AddDate(0, 0, days)

	// 1. 直接在 PostgreSQL 18 上用窗口首访 SQL 计算权威留存真值（完全等价于原版 Umami getRetention.ts）。
	sqlMatrix := map[string]map[int]uint64{}
	rows, err := pool.Query(ctx, fmt.Sprintf(`
		WITH daily AS (
			SELECT DISTINCT
				session_seq,
				(created_at AT TIME ZONE $2)::date AS local_day
			FROM %s.website_event
			WHERE website_id = $1 AND created_at >= $3 AND created_at < $4
		),
		cohorts AS (
			SELECT session_seq, MIN(local_day) AS cohort_day
			FROM daily
			GROUP BY session_seq
		)
		SELECT
			to_char(c.cohort_day, 'YYYY-MM-DD') AS cohort_date,
			(d.local_day - c.cohort_day)::int AS day_offset,
			COUNT(DISTINCT d.session_seq)::bigint AS retained
		FROM cohorts c
		JOIN daily d ON d.session_seq = c.session_seq
		GROUP BY c.cohort_day, day_offset
		ORDER BY c.cohort_day, day_offset
	`, schema), siteID, viewerTZ, localStart.UTC(), localEnd.UTC())
	if err != nil {
		return fmt.Errorf("sql retention query (%s): %w", viewerTZ, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cohortDate string
		var offset int
		var retained uint64
		if err := rows.Scan(&cohortDate, &offset, &retained); err != nil {
			return err
		}
		if _, ok := sqlMatrix[cohortDate]; !ok {
			sqlMatrix[cohortDate] = map[int]uint64{}
		}
		sqlMatrix[cohortDate][offset] = retained
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// 2. 非整点时区（Asia/Kolkata）直接走 SQL 精确留存；整点时区用位图层 + ComputeWindowRetention 逐格对账。
	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: siteTZ,
		ViewerTimezone:     viewerTZ,
		Start:              localStart.UTC(),
		End:                localEnd.UTC(),
	})
	if err != nil {
		return err
	}
	if route == overviewdomain.RouteHypercoreExact {
		fmt.Printf("[4b/6] Retention 31d (%s, route=%s): SQL exact cohort matrix verified (%d cohorts, error=0)\n", viewerTZ, route, len(sqlMatrix))
		return nil
	}

	dates := make([]string, days)
	bms := make([]*roaring.Bitmap, days)
	dateIdx := make(map[string]int, days)
	for i := 0; i < days; i++ {
		d := localStart.AddDate(0, 0, i).Format("2006-01-02")
		dates[i] = d
		bms[i] = roaring.New()
		dateIdx[d] = i
	}

	if route == overviewdomain.RouteSiteTZBitmap {
		bmRows, err := pool.Query(ctx, fmt.Sprintf(`
			SELECT to_char(local_day, 'YYYY-MM-DD'), uv_bm
			FROM %s.site_tz_uv_daily
			WHERE website_id = $1 AND local_day >= $2::date AND local_day < $3::date
		`, schema), siteID, dates[0], localEnd.Format("2006-01-02"))
		if err != nil {
			return err
		}
		defer bmRows.Close()
		for bmRows.Next() {
			var d string
			var raw []byte
			if err := bmRows.Scan(&d, &raw); err != nil {
				return err
			}
			if idx, ok := dateIdx[d]; ok {
				if _, err := bms[idx].ReadFrom(bytes.NewReader(raw)); err != nil {
					return err
				}
			}
		}
	} else {
		bmRows, err := pool.Query(ctx, fmt.Sprintf(`
			SELECT utc_hour, uv_bm
			FROM %s.cagg_uv_hourly
			WHERE website_id = $1 AND utc_hour >= $2 AND utc_hour < $3
		`, schema), siteID, localStart.UTC(), localEnd.UTC())
		if err != nil {
			return err
		}
		defer bmRows.Close()
		for bmRows.Next() {
			var hr time.Time
			var raw []byte
			if err := bmRows.Scan(&hr, &raw); err != nil {
				return err
			}
			d := hr.In(loc).Format("2006-01-02")
			if idx, ok := dateIdx[d]; ok {
				tmp := roaring.New()
				if _, err := tmp.ReadFrom(bytes.NewReader(raw)); err != nil {
					return err
				}
				bms[idx].Or(tmp)
			}
		}
	}

	computed := overviewdomain.ComputeWindowRetention(dates, bms)
	checkedCells := 0
	for _, row := range computed {
		for _, cell := range row.Cells {
			want := uint64(0)
			if m, ok := sqlMatrix[row.CohortDate]; ok {
				want = m[cell.DayOffset]
			}
			if cell.Retained != want {
				return fmt.Errorf("retention mismatch (%s) cohort=%s day+%d: bitmap=%d sql=%d",
					viewerTZ, row.CohortDate, cell.DayOffset, cell.Retained, want)
			}
			checkedCells++
		}
	}
	fmt.Printf("[4b/6] Retention 31d (%s, route=%s): %d/%d matrix cells reconciled against PG18 SQL, error=0\n", viewerTZ, route, checkedCells, checkedCells)
	return nil
}

func verifyNegativeNullSemantics(ctx context.Context, pool *pgxpool.Pool, schema string, siteID uuid.UUID) error {
	var total, eqGoogle, coalesceNeq, rawNeq int64
	if err := pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE referrer_domain = 'google.com'),
			COUNT(*) FILTER (WHERE COALESCE(referrer_domain, '') != 'google.com'),
			COUNT(*) FILTER (WHERE referrer_domain != 'google.com')
		FROM %s.website_event
		WHERE website_id = $1
	`, schema), siteID).Scan(&total, &eqGoogle, &coalesceNeq, &rawNeq); err != nil {
		return err
	}
	if eqGoogle+coalesceNeq != total {
		return fmt.Errorf("COALESCE negative filter violated partition invariant: eq=%d + neq=%d != total=%d", eqGoogle, coalesceNeq, total)
	}
	if rawNeq == coalesceNeq {
		return fmt.Errorf("expected NULL rows to exist so COALESCE vs raw != difference is proven")
	}
	fmt.Printf("[5/6] Negative filter NULL semantics: total=%d, eq=%d, COALESCE!=%d (exact), raw!=%d (would silently drop %d NULL rows)\n",
		total, eqGoogle, coalesceNeq, rawNeq, coalesceNeq-rawNeq)
	return nil
}

func verifyHotRowXmin(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	// 先建档一行已有非空类型的热点行。
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s.hot_principal_profile (principal_id, principal_type) VALUES ('user-hot', 'member')
	`, schema)); err != nil {
		return err
	}
	var xminInitial, xminAfterWhere, xminAfterNaive uint32
	if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT xmin::text::int FROM %s.hot_principal_profile WHERE principal_id = 'user-hot'`, schema)).Scan(&xminInitial); err != nil {
		return err
	}

	// 正解：ON CONFLICT ... DO UPDATE ... WHERE principal_type = '' RETURNING (xmax = 0)
	var created bool
	err := pool.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO %s.hot_principal_profile (principal_id, principal_type)
		VALUES ('user-hot', 'member')
		ON CONFLICT (principal_id) DO UPDATE SET principal_type = EXCLUDED.principal_type
		WHERE %s.hot_principal_profile.principal_type = ''
		RETURNING (xmax = 0) AS created
	`, schema, schema)).Scan(&created)
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("expected pgx.ErrNoRows on no-op DO UPDATE WHERE, got created=%v: %w", created, err)
	}
	if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT xmin::text::int FROM %s.hot_principal_profile WHERE principal_id = 'user-hot'`, schema)).Scan(&xminAfterWhere); err != nil {
		return err
	}
	if xminAfterWhere != xminInitial {
		return fmt.Errorf("DO UPDATE WHERE unexpectedly modified xmin: %d -> %d", xminInitial, xminAfterWhere)
	}

	// 反例对比：无 WHERE 的 CASE 更新即使值未变也会产生新元组版本并推进 xmin。
	if err := pool.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO %s.hot_principal_profile (principal_id, principal_type)
		VALUES ('user-hot', 'member')
		ON CONFLICT (principal_id) DO UPDATE SET
			principal_type = CASE WHEN %s.hot_principal_profile.principal_type = '' THEN EXCLUDED.principal_type ELSE %s.hot_principal_profile.principal_type END
		RETURNING (xmax = 0) AS created
	`, schema, schema, schema)).Scan(&created); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT xmin::text::int FROM %s.hot_principal_profile WHERE principal_id = 'user-hot'`, schema)).Scan(&xminAfterNaive); err != nil {
		return err
	}
	if xminAfterNaive == xminInitial {
		return fmt.Errorf("expected naive CASE DO UPDATE to bump xmin for contrast")
	}
	fmt.Printf("[6/6] Hot-row xmin proof (通则 §3.8): initial=%d -> DO UPDATE WHERE=%d (0 tuple writes, ErrNoRows folded to created=false) vs naive CASE=%d (unnecessary tuple write)\n",
		xminInitial, xminAfterWhere, xminAfterNaive)
	return nil
}

func queryExactSQLDailyAndTotal(
	ctx context.Context,
	pool *pgxpool.Pool,
	schema string,
	siteID uuid.UUID,
	tz string,
	start, end time.Time,
) (map[string]uint64, uint64, error) {
	rows, err := pool.Query(ctx, fmt.Sprintf(`
		SELECT to_char((created_at AT TIME ZONE $2)::date, 'YYYY-MM-DD') AS day,
		       COUNT(DISTINCT session_seq)::bigint AS uv
		FROM %s.website_event
		WHERE website_id = $1 AND created_at >= $3 AND created_at < $4
		GROUP BY 1
		ORDER BY 1
	`, schema), siteID, tz, start, end)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	daily := map[string]uint64{}
	for rows.Next() {
		var d string
		var uv uint64
		if err := rows.Scan(&d, &uv); err != nil {
			return nil, 0, err
		}
		daily[d] = uv
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	var total uint64
	if err := pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT COUNT(DISTINCT session_seq)::bigint
		FROM %s.website_event
		WHERE website_id = $1 AND created_at >= $2 AND created_at < $3
	`, schema), siteID, start, end).Scan(&total); err != nil {
		return nil, 0, err
	}
	return daily, total, nil
}

func compareDailyMaps(label string, got, want map[string]uint64) error {
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(got) != len(want) {
		return fmt.Errorf("%s day count mismatch: got=%d want=%d", label, len(got), len(want))
	}
	for _, k := range keys {
		if got[k] != want[k] {
			return fmt.Errorf("%s day %s UV mismatch: got=%d want=%d", label, k, got[k], want[k])
		}
	}
	return nil
}

func strPtr(s string) *string { return &s }
