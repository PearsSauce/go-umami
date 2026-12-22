-- name: ListSiteTZDailyForUpdate :many
SELECT
    local_day, report_timezone, uv_bm, pageviews, events, visits, bounces, total_duration_sec
FROM analytics_site_tz_uv_daily
WHERE website_id = $1
  AND local_day = ANY($2::date[])
FOR UPDATE;

-- name: UpsertSiteTZDaily :execrows
INSERT INTO analytics_site_tz_uv_daily (
    website_id, report_timezone, local_day, uv_bm, pageviews, events, visits, bounces, total_duration_sec, visit_stats_backfilled, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, TRUE, $10
)
ON CONFLICT (website_id, local_day) DO UPDATE
SET report_timezone = EXCLUDED.report_timezone,
    uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
    visits = EXCLUDED.visits,
    bounces = EXCLUDED.bounces,
    total_duration_sec = EXCLUDED.total_duration_sec,
    visit_stats_backfilled = TRUE,
    updated_at = EXCLUDED.updated_at
-- 部分明细已被旧版清理时，禁止用不完整的源数据覆盖更完整的旧日行。
WHERE analytics_site_tz_uv_daily.pageviews <= EXCLUDED.pageviews
  AND analytics_site_tz_uv_daily.events <= EXCLUDED.events;

-- name: UpsertSiteTZDailyBatch :exec
INSERT INTO analytics_site_tz_uv_daily (
    website_id, report_timezone, local_day, uv_bm, pageviews, events, visits, bounces, total_duration_sec, visit_stats_backfilled, updated_at
)
SELECT
    $1::uuid,
    UNNEST($2::varchar[]),
    UNNEST($3::date[]),
    UNNEST($4::bytea[]),
    UNNEST($5::bigint[]),
    UNNEST($6::bigint[]),
    UNNEST($7::bigint[]),
    UNNEST($8::bigint[]),
    UNNEST($9::bigint[]),
    TRUE,
    $10::timestamptz
ON CONFLICT (website_id, local_day) DO UPDATE
SET report_timezone = EXCLUDED.report_timezone,
    uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
    visits = EXCLUDED.visits,
    bounces = EXCLUDED.bounces,
    total_duration_sec = EXCLUDED.total_duration_sec,
    visit_stats_backfilled = TRUE,
    updated_at = EXCLUDED.updated_at;

-- name: ListUTCHourlyForUpdate :many
SELECT
    utc_hour, uv_bm, pageviews, events
FROM analytics_cagg_uv_hourly
WHERE website_id = $1
  AND utc_hour = ANY($2::timestamptz[])
FOR UPDATE;

-- name: UpsertUTCHourly :exec
INSERT INTO analytics_cagg_uv_hourly (
    website_id, utc_hour, uv_bm, pageviews, events, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6
)
ON CONFLICT (website_id, utc_hour) DO UPDATE
SET uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
    updated_at = EXCLUDED.updated_at;

-- name: UpsertUTCHourlyBatch :exec
INSERT INTO analytics_cagg_uv_hourly (
    website_id, utc_hour, uv_bm, pageviews, events, updated_at
)
SELECT
    $1::uuid,
    UNNEST($2::timestamptz[]),
    UNNEST($3::bytea[]),
    UNNEST($4::bigint[]),
    UNNEST($5::bigint[]),
    $6::timestamptz
ON CONFLICT (website_id, utc_hour) DO UPDATE
SET uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
    updated_at = EXCLUDED.updated_at;

-- name: GetDimHourlyForUpdate :one
SELECT
    uv_bm, pageviews, events
FROM analytics_dim_uv_hourly
WHERE website_id = $1
  AND utc_hour = $2
  AND dim_type = $3
  AND dim_value = $4
FOR UPDATE;

-- name: ListDimHourlyForUpdate :many
SELECT
    d.utc_hour, d.dim_type, d.dim_value, d.uv_bm, d.pageviews, d.events
FROM analytics_dim_uv_hourly AS d
JOIN (
    SELECT
        UNNEST($2::timestamptz[]) AS utc_hour,
        UNNEST($3::smallint[]) AS dim_type,
        UNNEST($4::text[]) AS dim_value
) AS k
  ON d.utc_hour = k.utc_hour
 AND d.dim_type = k.dim_type
 AND d.dim_value = k.dim_value
WHERE d.website_id = $1
ORDER BY d.utc_hour ASC, d.dim_type ASC, d.dim_value ASC
FOR UPDATE OF d;

-- name: ListDimHourlyCounts :many
SELECT
    utc_hour,
    dim_type,
    COUNT(*)::int AS value_count
FROM analytics_dim_uv_hourly
WHERE website_id = $1
  AND utc_hour = ANY($2::timestamptz[])
GROUP BY utc_hour, dim_type;

-- name: UpsertDimHourly :exec
INSERT INTO analytics_dim_uv_hourly (
    website_id, utc_hour, dim_type, dim_value, uv_bm, pageviews, events
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
ON CONFLICT (website_id, utc_hour, dim_type, dim_value) DO UPDATE
SET uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events;

-- name: UpsertDimHourlyBatch :exec
INSERT INTO analytics_dim_uv_hourly (
    website_id, utc_hour, dim_type, dim_value, uv_bm, pageviews, events
)
SELECT
    $1::uuid,
    UNNEST($2::timestamptz[]),
    UNNEST($3::smallint[]),
    UNNEST($4::text[]),
    UNNEST($5::bytea[]),
    UNNEST($6::bigint[]),
    UNNEST($7::bigint[])
ON CONFLICT (website_id, utc_hour, dim_type, dim_value) DO UPDATE
SET uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events;

-- name: UpsertDimHourlyOverflowBatch :exec
INSERT INTO analytics_dim_hourly_overflow (
    website_id, utc_hour, dim_type, overflow_events, marked_at
)
SELECT
    $1::uuid,
    UNNEST($2::timestamptz[]),
    UNNEST($3::smallint[]),
    UNNEST($4::bigint[]),
    $5::timestamptz
ON CONFLICT (website_id, utc_hour, dim_type) DO UPDATE
SET overflow_events = analytics_dim_hourly_overflow.overflow_events + EXCLUDED.overflow_events,
    marked_at = EXCLUDED.marked_at;

-- name: DeleteDimHourlyOverflowBySite :execrows
DELETE FROM analytics_dim_hourly_overflow
WHERE website_id = $1;

-- name: DeleteExpiredDimHourlyOverflow :execrows
DELETE FROM analytics_dim_hourly_overflow
WHERE utc_hour < $1;

-- name: ListVisitSummariesForUpdate :many
SELECT
    started_at, visit_id, first_event_at, ended_at, pageviews
FROM analytics_visit_summary
WHERE website_id = $1
  AND started_at >= $2
  AND started_at <= $3
  AND visit_id = ANY($4::uuid[])
FOR UPDATE;

-- name: UpsertVisitSummary :exec
INSERT INTO analytics_visit_summary (
    website_id, started_at, visit_id, session_seq, first_event_at, ended_at, pageviews, entry_path, exit_path
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
ON CONFLICT (website_id, started_at, visit_id) DO UPDATE
SET first_event_at = LEAST(analytics_visit_summary.first_event_at, EXCLUDED.first_event_at),
    ended_at = GREATEST(analytics_visit_summary.ended_at, EXCLUDED.ended_at),
    pageviews = analytics_visit_summary.pageviews + EXCLUDED.pageviews,
    entry_path = CASE
        WHEN EXCLUDED.first_event_at < analytics_visit_summary.first_event_at THEN EXCLUDED.entry_path
        ELSE analytics_visit_summary.entry_path
    END,
    exit_path = CASE
        WHEN EXCLUDED.ended_at >= analytics_visit_summary.ended_at THEN EXCLUDED.exit_path
        ELSE analytics_visit_summary.exit_path
    END
WHERE EXCLUDED.pageviews > 0
   OR EXCLUDED.ended_at > analytics_visit_summary.ended_at
   OR EXCLUDED.first_event_at < analytics_visit_summary.first_event_at;

-- name: UpsertVisitSummariesBatch :exec
INSERT INTO analytics_visit_summary (
    website_id, started_at, visit_id, session_seq, first_event_at, ended_at, pageviews, entry_path, exit_path
)
SELECT
    $1::uuid,
    UNNEST($2::timestamptz[]),
    UNNEST($3::uuid[]),
    UNNEST($4::int4[]),
    UNNEST($5::timestamptz[]),
    UNNEST($6::timestamptz[]),
    UNNEST($7::int4[]),
    UNNEST($8::varchar[]),
    UNNEST($9::varchar[])
ON CONFLICT (website_id, started_at, visit_id) DO UPDATE
SET first_event_at = LEAST(analytics_visit_summary.first_event_at, EXCLUDED.first_event_at),
    ended_at = GREATEST(analytics_visit_summary.ended_at, EXCLUDED.ended_at),
    pageviews = analytics_visit_summary.pageviews + EXCLUDED.pageviews,
    entry_path = CASE
        WHEN EXCLUDED.first_event_at < analytics_visit_summary.first_event_at THEN EXCLUDED.entry_path
        ELSE analytics_visit_summary.entry_path
    END,
    exit_path = CASE
        WHEN EXCLUDED.ended_at >= analytics_visit_summary.ended_at THEN EXCLUDED.exit_path
        ELSE analytics_visit_summary.exit_path
    END
WHERE EXCLUDED.pageviews > 0
   OR EXCLUDED.ended_at > analytics_visit_summary.ended_at
   OR EXCLUDED.first_event_at < analytics_visit_summary.first_event_at;

-- name: DeleteSiteTZDailyBySite :execrows
DELETE FROM analytics_site_tz_uv_daily
WHERE website_id = $1;

-- name: DeleteSiteArchiveTotalsBySite :execrows
DELETE FROM analytics_site_archive_totals
WHERE website_id = $1;

-- name: DeleteUTCHourlyBySite :execrows
DELETE FROM analytics_cagg_uv_hourly
WHERE website_id = $1;

-- name: DeleteDimHourlyBySite :execrows
DELETE FROM analytics_dim_uv_hourly
WHERE website_id = $1;

-- name: DeleteVisitSummaryBySite :execrows
DELETE FROM analytics_visit_summary
WHERE website_id = $1;

-- name: DeleteExpiredUTCHourly :execrows
DELETE FROM analytics_cagg_uv_hourly
WHERE utc_hour < $1;

-- name: DeleteExpiredDimHourlyBatch :execrows
DELETE FROM analytics_dim_uv_hourly AS target
WHERE (target.website_id, target.utc_hour, target.dim_type, target.dim_value) IN (
    SELECT src.website_id, src.utc_hour, src.dim_type, src.dim_value
    FROM analytics_dim_uv_hourly AS src
    WHERE src.utc_hour < $1
    ORDER BY src.utc_hour ASC
    LIMIT $2
);

-- name: DeleteExpiredVisitSummaryBatch :execrows
DELETE FROM analytics_visit_summary AS target
WHERE (target.website_id, target.started_at, target.visit_id) IN (
    SELECT src.website_id, src.started_at, src.visit_id
    FROM analytics_visit_summary AS src
    WHERE src.started_at < $1
    ORDER BY src.started_at ASC
    LIMIT $2
);

-- name: ListWebsitesWithExpiredSiteTZDaily :many
SELECT DISTINCT website_id
FROM analytics_site_tz_uv_daily
WHERE local_day < $1
ORDER BY website_id ASC;

-- name: ListExpiredSiteTZDailyBySiteForUpdate :many
SELECT
    local_day, report_timezone, uv_bm, pageviews, events, visits, bounces, total_duration_sec
FROM analytics_site_tz_uv_daily
WHERE website_id = $1
  AND local_day < $2
ORDER BY local_day ASC
FOR UPDATE;

-- name: GetSiteArchiveTotalsForUpdate :one
SELECT
    website_id, first_day, archived_before_day, uv_bm, pageviews, events, visits, bounces, total_duration_sec
FROM analytics_site_archive_totals
WHERE website_id = $1
FOR UPDATE;

-- name: UpsertSiteArchiveTotals :exec
INSERT INTO analytics_site_archive_totals (
    website_id, first_day, archived_before_day, uv_bm, pageviews, events, visits, bounces, total_duration_sec, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
ON CONFLICT (website_id) DO UPDATE
SET first_day = LEAST(analytics_site_archive_totals.first_day, EXCLUDED.first_day),
    archived_before_day = GREATEST(analytics_site_archive_totals.archived_before_day, EXCLUDED.archived_before_day),
    uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
    visits = EXCLUDED.visits,
    bounces = EXCLUDED.bounces,
    total_duration_sec = EXCLUDED.total_duration_sec,
    updated_at = EXCLUDED.updated_at;

-- name: DeleteExpiredSiteTZDailyBySite :execrows
DELETE FROM analytics_site_tz_uv_daily
WHERE website_id = $1
  AND local_day < $2;

-- name: CountExpiredDimHourly :one
SELECT COUNT(*)::bigint
FROM analytics_dim_uv_hourly
WHERE utc_hour < $1;

-- name: CountExpiredVisitSummary :one
SELECT COUNT(*)::bigint
FROM analytics_visit_summary
WHERE started_at < $1;

-- name: CountExpiredUTCHourly :one
SELECT COUNT(*)::bigint
FROM analytics_cagg_uv_hourly
WHERE utc_hour < $1;

-- name: CountExpiredSiteTZDaily :one
SELECT COUNT(*)::bigint
FROM analytics_site_tz_uv_daily
WHERE local_day < $1;

-- name: CountAllSiteTZDaily :one
SELECT COUNT(*)::bigint
FROM analytics_site_tz_uv_daily;

-- name: CountSiteArchiveTotals :one
SELECT COUNT(*)::bigint
FROM analytics_site_archive_totals;

-- name: ListDailyRowsMissingVisitStats :many
SELECT
    website_id, report_timezone, local_day
FROM analytics_site_tz_uv_daily
WHERE NOT visit_stats_backfilled
  AND visits = 0
  AND (pageviews > 0 OR events > 0)
  AND local_day <= $1
ORDER BY local_day ASC, website_id ASC
LIMIT $2;

-- name: GetEarliestPendingBackfillDay :one
SELECT
    local_day
FROM analytics_site_tz_uv_daily
WHERE NOT visit_stats_backfilled
  AND visits = 0
  AND (pageviews > 0 OR events > 0)
  AND local_day <= $1
ORDER BY local_day ASC
LIMIT 1;

-- name: UpdateSiteTZDailyVisitStats :execrows
UPDATE analytics_site_tz_uv_daily
SET visits = $3,
    bounces = $4,
    total_duration_sec = $5,
    visit_stats_backfilled = TRUE,
    updated_at = $6
WHERE website_id = $1
  AND local_day = $2
  AND NOT visit_stats_backfilled
  AND visits = 0
  AND (pageviews > 0 OR events > 0);

-- name: MarkSiteTZDailyVisitBackfilled :execrows
UPDATE analytics_site_tz_uv_daily
SET visit_stats_backfilled = TRUE,
    updated_at = $3
WHERE website_id = $1
  AND local_day = $2
  AND NOT visit_stats_backfilled;

-- name: AdvanceDimCompleteSince :exec
INSERT INTO analytics_rollup_coverage (id, dim_complete_since, updated_at)
VALUES (1, $1, $2)
ON CONFLICT (id) DO UPDATE
SET dim_complete_since = GREATEST(
        COALESCE(analytics_rollup_coverage.dim_complete_since, EXCLUDED.dim_complete_since),
        EXCLUDED.dim_complete_since
    ),
    updated_at = EXCLUDED.updated_at;

-- name: AdvanceHourlyCompleteSince :exec
INSERT INTO analytics_rollup_coverage (id, hourly_complete_since, updated_at)
VALUES (1, $1, $2)
ON CONFLICT (id) DO UPDATE
SET hourly_complete_since = GREATEST(
        COALESCE(analytics_rollup_coverage.hourly_complete_since, EXCLUDED.hourly_complete_since),
        EXCLUDED.hourly_complete_since
    ),
    updated_at = EXCLUDED.updated_at;

-- name: DeleteDailyBackfillBySite :exec
DELETE FROM analytics_daily_backfill WHERE website_id = $1;

-- name: FirstPendingDailyEvent :one
-- 部分旧站只剩小时桶，首次检查历史缺口前也须保护这些证据。
SELECT source.created_at
FROM analytics_daily_backfill b
JOIN LATERAL (
    (SELECT i.created_at FROM ingest_website_events i
     WHERE i.website_id = b.website_id ORDER BY i.created_at LIMIT 1)
    UNION ALL
    (SELECT h.utc_hour AS created_at FROM analytics_cagg_uv_hourly h
     WHERE h.website_id = b.website_id ORDER BY h.utc_hour LIMIT 1)
) source ON TRUE
WHERE b.pending
ORDER BY source.created_at LIMIT 1;

-- name: LockDailyBackfill :one
SELECT b.website_id, b.next_at, w.report_timezone
FROM analytics_daily_backfill b
JOIN workspace_websites w ON w.id = b.website_id
WHERE b.pending
ORDER BY b.next_at, b.website_id
LIMIT 1 FOR UPDATE OF b;

-- name: NextDailyEvent :one
SELECT created_at FROM ingest_website_events
WHERE website_id = $1 AND created_at >= $2
ORDER BY created_at LIMIT 1;

-- name: HasLostHourlyEvents :one
-- 可用的最早小时若比剩余明细多，已过期的历史无法靠回填还原。
SELECT EXISTS (
    SELECT 1 FROM (
        SELECT c.website_id, c.utc_hour, c.pageviews, c.events
        FROM analytics_cagg_uv_hourly c WHERE c.website_id = $1
        ORDER BY c.utc_hour LIMIT 1
    ) h
    WHERE h.pageviews + h.events > (
        SELECT COUNT(*) FROM ingest_website_events e
        WHERE e.website_id = h.website_id AND e.created_at >= h.utc_hour
          AND e.created_at < h.utc_hour + INTERVAL '1 hour'
    )
)::boolean;

-- name: DailyBackfillEvents :one
-- 未汇总批次继续走原增量路径。只算已提交的汇总贡献，避免后续推进 xid8 时重复累加。
-- 访次 ID 按 UTC 小时生成，扩展扫描到两端的完整小时，将跨午夜访次归入首事件日。
WITH visits AS (
    SELECT e.visit_id, e.session_seq,
           MIN(e.created_at) AS first_at, MAX(e.created_at) AS last_at,
           COUNT(*) FILTER (WHERE e.event_type = 1) AS total_pv,
           COUNT(*) FILTER (WHERE e.event_type = 1 AND e.created_at >= sqlc.arg(day_start)::timestamptz AND e.created_at < sqlc.arg(day_end)::timestamptz) AS pv,
           COUNT(*) FILTER (WHERE e.event_type = 2 AND e.created_at >= sqlc.arg(day_start)::timestamptz AND e.created_at < sqlc.arg(day_end)::timestamptz) AS ev
    FROM ingest_website_events e
    WHERE e.website_id = sqlc.arg(website_id)
      AND e.created_at >= sqlc.arg(scan_start) AND e.created_at < sqlc.arg(scan_end)
      AND NOT EXISTS (SELECT 1 FROM ingest_batch_watermark w WHERE NOT w.processed AND w.batch_id = e.batch_id)
    GROUP BY e.visit_id, e.session_seq
)
SELECT COALESCE(ARRAY_AGG(DISTINCT session_seq), ARRAY[]::int[])::int[] AS seqs,
       COALESCE(SUM(pv), 0)::bigint AS pageviews, COALESCE(SUM(ev), 0)::bigint AS events,
       COUNT(*) FILTER (WHERE first_at >= sqlc.arg(day_start)::timestamptz)::bigint AS visits,
       COUNT(*) FILTER (WHERE first_at >= sqlc.arg(day_start)::timestamptz AND total_pv <= 1)::bigint AS bounces,
       COALESCE(SUM(ROUND(EXTRACT(EPOCH FROM (last_at - first_at)))) FILTER (WHERE first_at >= sqlc.arg(day_start)::timestamptz), 0)::bigint AS duration_sec
FROM visits WHERE pv + ev > 0;

-- name: UpdateDailyBackfill :exec
UPDATE analytics_daily_backfill SET next_at = sqlc.arg(next_at), pending = sqlc.arg(pending),
    history_gap = history_gap OR sqlc.arg(history_gap)::boolean
WHERE website_id = sqlc.arg(website_id);
