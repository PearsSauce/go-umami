-- name: GetRetentionBounds :one
-- 水位与待汇总批次必须和后续位图查询共用同一快照，避免清理或汇总提交后混读。
SELECT ec.detail_complete_since, c.hourly_complete_since,
       a.first_day, a.archived_before_day,
       COALESCE(b.pending, FALSE)::boolean AS daily_backfill_pending,
       COALESCE(b.history_gap, FALSE)::boolean AS history_gap,
       d.local_day, h.utc_hour, e.created_at,
       EXISTS (
           SELECT 1 FROM ingest_batch_watermark w
           WHERE w.website_id = site.id AND NOT w.processed
             AND w.max_created_at >= sqlc.arg(start_at) AND w.min_created_at < sqlc.arg(end_at)
       ) AS pending_batches,
       EXISTS (
           SELECT 1 FROM analytics_site_tz_uv_daily sd
           WHERE sd.website_id = site.id AND sd.local_day BETWEEN sqlc.arg(start_day)::date AND sqlc.arg(end_day)::date
             AND sd.report_timezone <> sqlc.arg(site_tz)
       ) AS timezone_changed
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

-- name: ListPendingRetentionVisitors :many
-- 明细已部分过期时，仅将尚未汇总的新增记录并入保留的完整位图。
SELECT DISTINCT (e.created_at AT TIME ZONE sqlc.arg(viewer_tz)::text)::date AS local_day, e.session_seq
FROM ingest_batch_watermark w
JOIN ingest_website_events e ON e.batch_id = w.batch_id AND e.website_id = w.website_id
WHERE NOT w.processed AND w.website_id = sqlc.arg(website_id) AND e.batch_id > 0
  AND w.max_created_at >= sqlc.arg(start_at) AND w.min_created_at < sqlc.arg(end_at)
  AND e.created_at >= sqlc.arg(start_at) AND e.created_at < sqlc.arg(end_at);
