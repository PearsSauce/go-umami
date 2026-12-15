-- name: CreateWebsite :exec
INSERT INTO workspace_websites (
    id, user_id, team_id, name, domain, share_id, report_timezone, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: GetWebsiteByID :one
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE id = $1 AND deleted_at IS NULL;

-- name: GetWebsiteByShareID :one
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE share_id = $1 AND deleted_at IS NULL;

-- name: UpdateWebsite :one
UPDATE workspace_websites
SET name = $2,
    domain = $3,
    report_timezone = $4,
    updated_at = $5
WHERE id = $1
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: ResetWebsiteTimestamp :one
UPDATE workspace_websites
SET reset_at = $2,
    updated_at = $2
WHERE id = $1
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: SoftDeleteWebsite :execrows
UPDATE workspace_websites
SET deleted_at = $2,
    share_id = NULL,
    updated_at = $2
WHERE id = $1
  AND deleted_at IS NULL;

-- name: UpdateWebsiteShareID :one
UPDATE workspace_websites
SET share_id = $2,
    updated_at = $3
WHERE id = $1
  AND user_id = $4
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: UpdateWebsiteShareIDByID :one
UPDATE workspace_websites
SET share_id = $2,
    updated_at = $3
WHERE id = $1
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: AssignWebsiteTeam :one
UPDATE workspace_websites
SET team_id = $2,
    updated_at = $3
WHERE id = $1
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: ListWebsitesByUser :many
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE user_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ListVisibleWebsites :many
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE deleted_at IS NULL
  AND (user_id = $1 OR team_id = ANY($2::uuid[]))
ORDER BY created_at DESC
LIMIT $3 OFFSET $4;
