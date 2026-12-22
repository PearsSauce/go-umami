-- name: GetSiteDataBounds :one
-- 同一快照读取明细和清理边界，防止并发 GC 造成两次读取分别落在提交前后。
SELECT a.first_day, a.archived_before_day,
       d.local_day, h.utc_hour, e.created_at,
       c.dim_complete_since, c.dim_events_complete_since, c.hourly_complete_since,
       ec.detail_complete_since,
       COALESCE(b.pending, FALSE)::boolean AS daily_backfill_pending,
       COALESCE(b.history_gap, FALSE)::boolean AS history_gap
FROM (SELECT sqlc.arg(website_id)::uuid AS id) AS site
LEFT JOIN analytics_site_archive_totals a ON a.website_id = site.id
LEFT JOIN analytics_rollup_coverage c ON c.id = 1
LEFT JOIN ingest_event_coverage ec ON ec.website_id = site.id
LEFT JOIN analytics_daily_backfill b ON b.website_id = site.id
LEFT JOIN LATERAL (
    SELECT ad.local_day FROM analytics_site_tz_uv_daily ad
    WHERE ad.website_id = site.id ORDER BY ad.local_day LIMIT 1
) d ON TRUE
LEFT JOIN LATERAL (
    SELECT ah.utc_hour FROM analytics_cagg_uv_hourly ah
    WHERE ah.website_id = site.id ORDER BY ah.utc_hour LIMIT 1
) h ON TRUE
LEFT JOIN LATERAL (
    SELECT ie.created_at FROM ingest_website_events ie
    WHERE ie.website_id = site.id ORDER BY ie.created_at LIMIT 1
) e ON TRUE;

-- name: ListSiteHistory :many
-- 归档和日行必须在同一快照读取，防止并发归档把两次查询之间的日行折叠掉。
-- 存量修复期间跳过不完整的日行，完整自然日的零访次则保留原值，避免跨午夜会话重复计次。
WITH daily AS NOT MATERIALIZED (
    SELECT d.local_day, d.report_timezone, d.uv_bm, d.pageviews, d.events,
           d.visits, d.bounces, d.total_duration_sec, d.visit_stats_backfilled
    FROM analytics_site_tz_uv_daily d
    WHERE d.website_id = sqlc.arg(website_id)
      AND d.local_day >= COALESCE(sqlc.narg(start_day)::date, '-infinity'::date)
      AND d.local_day <= COALESCE(sqlc.narg(end_day)::date, 'infinity'::date)
      AND NOT EXISTS (
          SELECT 1 FROM analytics_daily_backfill b WHERE b.website_id = sqlc.arg(website_id) AND b.pending
      )
), missing_visits AS (
    SELECT d.local_day, e.visit_id,
           COUNT(*) FILTER (WHERE e.event_type = 1) AS pv_count,
           MIN(e.created_at) AS min_ts, MAX(e.created_at) AS max_ts
    FROM daily d
    JOIN ingest_website_events e ON e.website_id = sqlc.arg(website_id)
      AND e.created_at >= (d.local_day::timestamp AT TIME ZONE d.report_timezone)
      AND e.created_at < ((d.local_day + 1)::timestamp AT TIME ZONE d.report_timezone)
    WHERE NOT d.visit_stats_backfilled AND d.visits = 0 AND (d.pageviews > 0 OR d.events > 0)
    GROUP BY d.local_day, e.visit_id
), recovered AS (
    SELECT local_day, COUNT(*) AS visits, COUNT(*) FILTER (WHERE pv_count <= 1) AS bounces,
           ROUND(SUM(EXTRACT(EPOCH FROM (max_ts - min_ts))))::bigint AS total_duration_sec
    FROM missing_visits
    GROUP BY local_day
)
SELECT a.first_day AS local_day, to_char(a.archived_before_day, 'YYYY-MM-DD')::text AS archived_before,
       a.uv_bm, a.pageviews, a.events, a.visits, a.bounces, a.total_duration_sec
FROM analytics_site_archive_totals a
WHERE a.website_id = sqlc.arg(website_id)
  AND a.first_day >= COALESCE(sqlc.narg(start_day)::date, '-infinity'::date)
  AND a.archived_before_day - 1 <= COALESCE(sqlc.narg(end_day)::date, 'infinity'::date)
UNION ALL
SELECT d.local_day, ''::text, d.uv_bm, d.pageviews, d.events,
       COALESCE(r.visits, d.visits), COALESCE(r.bounces, d.bounces), COALESCE(r.total_duration_sec, d.total_duration_sec)
FROM daily d
LEFT JOIN recovered r ON r.local_day = d.local_day
ORDER BY local_day;
