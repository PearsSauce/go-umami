-- name: InsertWebVital :exec
INSERT INTO ingest_web_vitals (
    id, website_id, session_id, url_path, metric_name, metric_value,
    rating, navigation_type, device, browser, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10, $11
);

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
