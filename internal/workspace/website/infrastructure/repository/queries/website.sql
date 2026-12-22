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

-- name: GetWebsiteForUpdate :one
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE;

-- name: GetWebsiteLifecycleByID :one
SELECT
    id, report_timezone, reset_at, deleted_at
FROM workspace_websites
WHERE id = $1;

-- name: LockActiveWebsiteResets :many
SELECT id, reset_at
FROM workspace_websites
WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL
ORDER BY id
FOR SHARE;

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

-- name: ListAllWebsites :many
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountAllWebsites :one
SELECT COUNT(*)::bigint
FROM workspace_websites
WHERE deleted_at IS NULL;

-- name: TransferWebsiteOwnership :one
UPDATE workspace_websites
SET user_id = $2,
    team_id = $3,
    updated_at = $4
WHERE id = $1
  AND deleted_at IS NULL
RETURNING id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at;

-- name: ListWebsitesByTeam :many
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, reset_at, created_at, updated_at
FROM workspace_websites
WHERE team_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC;

-- name: CountWebsitesByTeamIDs :many
SELECT team_id, COUNT(*)::bigint AS site_count
FROM workspace_websites
WHERE team_id = ANY($1::uuid[]) AND deleted_at IS NULL
GROUP BY team_id;

-- name: DetachTeamWebsites :execrows
UPDATE workspace_websites
SET team_id = NULL,
    updated_at = $2
WHERE team_id = $1
  AND deleted_at IS NULL;
