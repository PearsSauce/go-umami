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

-- name: InsertLinkHitsBatch :one
-- 按固定顺序锁定仍存在的链接，防止写入期间删链。只有新增的明细才可累计。
WITH locked AS MATERIALIZED (
    SELECT id, website_id FROM workspace_links
    WHERE id = ANY(sqlc.arg(link_ids)::uuid[])
    ORDER BY id FOR NO KEY UPDATE
), fresh AS (
    INSERT INTO workspace_link_hits (id, link_id, website_id, referrer_domain, user_agent, created_at)
    SELECT src.id, src.link_id, src.website_id, src.referrer_domain, src.user_agent, src.created_at
    FROM (
        SELECT UNNEST(sqlc.arg(ids)::uuid[]) AS id,
               UNNEST(sqlc.arg(link_ids)::uuid[]) AS link_id,
               UNNEST(sqlc.arg(website_ids)::uuid[]) AS website_id,
               UNNEST(sqlc.arg(referrers)::text[]) AS referrer_domain,
               UNNEST(sqlc.arg(user_agents)::text[]) AS user_agent,
               UNNEST(sqlc.arg(created_at)::timestamptz[]) AS created_at
    ) src
    JOIN locked ON locked.id = src.link_id AND locked.website_id = src.website_id
    ORDER BY src.id
    ON CONFLICT (id) DO NOTHING
    RETURNING link_id
), changes AS (
    SELECT link_id, COUNT(*) AS delta
    FROM fresh GROUP BY link_id
), counted AS (
    UPDATE workspace_links AS l SET hit_count = l.hit_count + c.delta
    FROM changes c
    WHERE sqlc.arg(increment_counts)::boolean AND l.id = c.link_id
)
SELECT COUNT(*)::bigint AS inserted FROM fresh;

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
