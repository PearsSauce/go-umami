-- name: InsertWebVitalsBatch :execrows
-- 用入队时的事件时间和 ID 重放超表唯一键，提交结果不确定时不写入重复样本。
INSERT INTO ingest_web_vitals (
    id, website_id, session_id, url_path, metric_name, metric_value,
    rating, navigation_type, device, browser, created_at
)
SELECT UNNEST(sqlc.arg(ids)::uuid[]), UNNEST(sqlc.arg(website_ids)::uuid[]),
       UNNEST(sqlc.arg(session_ids)::uuid[]), UNNEST(sqlc.arg(paths)::text[]),
       UNNEST(sqlc.arg(metrics)::text[]), UNNEST(sqlc.arg(metric_values)::float8[]),
       UNNEST(sqlc.arg(ratings)::text[]), UNNEST(sqlc.arg(navigation_types)::text[]),
       UNNEST(sqlc.arg(devices)::text[]), UNNEST(sqlc.arg(browsers)::text[]),
       UNNEST(sqlc.arg(created_at)::timestamptz[])
ORDER BY 2, 11, 1
ON CONFLICT (website_id, created_at, id) DO NOTHING;

-- name: DeleteWebVitalsBySite :execrows
DELETE FROM ingest_web_vitals
WHERE website_id = $1;

-- name: CountExpiredWebVitals :one
SELECT COUNT(*)::bigint
FROM ingest_web_vitals
WHERE created_at < $1;

-- name: DeleteExpiredWebVitals :execrows
DELETE FROM ingest_web_vitals
WHERE created_at < $1;
