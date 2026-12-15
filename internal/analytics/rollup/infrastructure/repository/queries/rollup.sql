-- name: ListSiteTZDailyForUpdate :many
SELECT
    local_day, report_timezone, uv_bm, pageviews, events
FROM analytics_site_tz_uv_daily
WHERE website_id = $1
  AND local_day = ANY($2::date[])
FOR UPDATE;

-- name: UpsertSiteTZDaily :exec
INSERT INTO analytics_site_tz_uv_daily (
    website_id, report_timezone, local_day, uv_bm, pageviews, events, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
ON CONFLICT (website_id, local_day) DO UPDATE
SET report_timezone = EXCLUDED.report_timezone,
    uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews,
    events = EXCLUDED.events,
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
    uv_bm, pageviews
FROM analytics_dim_uv_hourly
WHERE website_id = $1
  AND utc_hour = $2
  AND dim_type = $3
  AND dim_value = $4
FOR UPDATE;

-- name: UpsertDimHourly :exec
INSERT INTO analytics_dim_uv_hourly (
    website_id, utc_hour, dim_type, dim_value, uv_bm, pageviews
) VALUES (
    $1, $2, $3, $4, $5, $6
)
ON CONFLICT (website_id, utc_hour, dim_type, dim_value) DO UPDATE
SET uv_bm = EXCLUDED.uv_bm,
    pageviews = EXCLUDED.pageviews;

-- name: UpsertVisitSummary :exec
INSERT INTO analytics_visit_summary (
    website_id, started_at, visit_id, session_seq, ended_at, pageviews, entry_path, exit_path
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
ON CONFLICT (website_id, started_at, visit_id) DO UPDATE
SET ended_at = GREATEST(analytics_visit_summary.ended_at, EXCLUDED.ended_at),
    pageviews = analytics_visit_summary.pageviews + EXCLUDED.pageviews,
    exit_path = CASE
        WHEN EXCLUDED.ended_at >= analytics_visit_summary.ended_at THEN EXCLUDED.exit_path
        ELSE analytics_visit_summary.exit_path
    END
WHERE EXCLUDED.pageviews > 0 OR EXCLUDED.ended_at > analytics_visit_summary.ended_at;

-- name: DeleteSiteTZDailyBySite :execrows
DELETE FROM analytics_site_tz_uv_daily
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

-- name: DeleteExpiredSiteTZDaily :execrows
DELETE FROM analytics_site_tz_uv_daily
WHERE local_day < $1;

-- name: DeleteExpiredUTCHourly :execrows
DELETE FROM analytics_cagg_uv_hourly
WHERE utc_hour < $1;

-- name: DeleteExpiredDimHourly :execrows
DELETE FROM analytics_dim_uv_hourly
WHERE utc_hour < $1;

-- name: DeleteExpiredVisitSummary :execrows
DELETE FROM analytics_visit_summary
WHERE started_at < $1;
