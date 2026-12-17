-- name: ListSiteTZDailyForUpdate :many
SELECT
    local_day, report_timezone, uv_bm, pageviews, events, visits, bounces, total_duration_sec
FROM analytics_site_tz_uv_daily
WHERE website_id = $1
  AND local_day = ANY($2::date[])
FOR UPDATE;

-- name: UpsertSiteTZDaily :exec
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

-- name: GetDimHourlyForUpdate :one
SELECT
    uv_bm, pageviews, events
FROM analytics_dim_uv_hourly
WHERE website_id = $1
  AND utc_hour = $2
  AND dim_type = $3
  AND dim_value = $4
FOR UPDATE;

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
