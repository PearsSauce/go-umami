-- name: CreateSegment :exec
INSERT INTO workspace_segments (
    id, website_id, created_by, kind, name, parameters, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
);

-- name: ListSegmentsByWebsite :many
SELECT
    id, website_id, created_by, kind, name, parameters, created_at, updated_at
FROM workspace_segments
WHERE website_id = $1
  AND ($2::varchar = '' OR kind = $2)
ORDER BY created_at DESC;

-- name: DeleteSegment :execrows
DELETE FROM workspace_segments
WHERE id = $1 AND website_id = $2;

-- name: CreateAnnotation :exec
INSERT INTO workspace_annotations (
    id, website_id, created_by, event_date, title, note, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
);

-- name: ListAnnotationsByWebsite :many
SELECT
    id, website_id, created_by, event_date, title, note, created_at, updated_at
FROM workspace_annotations
WHERE website_id = $1
  AND event_date >= $2::date
  AND event_date <= $3::date
ORDER BY event_date DESC, created_at DESC;

-- name: DeleteAnnotation :execrows
DELETE FROM workspace_annotations
WHERE id = $1 AND website_id = $2;
