-- name: CreateLink :one
INSERT INTO workspace_links (
    id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, 0, $8, $9, $10
)
RETURNING id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at;

-- name: ListLinksByWebsite :many
SELECT id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at
FROM workspace_links
WHERE website_id = $1
  AND ($2::text = '' OR kind = $2::text)
ORDER BY created_at DESC;

-- name: FindLinkByID :one
SELECT id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at
FROM workspace_links
WHERE website_id = $1 AND id = $2;

-- name: FindActiveLinkBySlug :one
SELECT id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at
FROM workspace_links
WHERE slug = $1 AND kind = $2 AND enabled = TRUE;

-- name: UpdateLink :one
UPDATE workspace_links
SET name = $3,
    target_url = $4,
    enabled = $5,
    updated_at = $6
WHERE website_id = $1 AND id = $2
RETURNING id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at;

-- name: DeleteLink :execrows
DELETE FROM workspace_links
WHERE website_id = $1 AND id = $2;

-- name: IncrementLinkHitCount :exec
UPDATE workspace_links
SET hit_count = hit_count + 1
WHERE id = $1;

-- name: IncrementLinkHitCountBy :exec
UPDATE workspace_links
SET hit_count = hit_count + $2
WHERE id = $1;

-- name: ListExistingLinkIDs :many
SELECT id
FROM workspace_links
WHERE id = ANY($1::uuid[]);

-- name: InsertLinkHit :exec
INSERT INTO workspace_link_hits (
    id, link_id, website_id, referrer_domain, user_agent, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6
);

-- name: ListLinkHits :many
SELECT id, link_id, website_id, referrer_domain, user_agent, created_at
FROM workspace_link_hits
WHERE website_id = $1 AND link_id = $2
ORDER BY created_at DESC
LIMIT $3;

-- name: CountExpiredLinkHits :one
SELECT COUNT(*)::bigint
FROM workspace_link_hits
WHERE created_at < $1;

-- name: DeleteExpiredLinkHitsBatch :execrows
DELETE FROM workspace_link_hits AS target
WHERE target.id IN (
    SELECT src.id
    FROM workspace_link_hits AS src
    WHERE src.created_at < $1
    ORDER BY src.created_at ASC
    LIMIT $2
);
