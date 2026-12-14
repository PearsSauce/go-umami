-- name: CreateWebsite :exec
INSERT INTO workspace_websites (
    id, user_id, team_id, name, domain, share_id, report_timezone, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: GetWebsiteByID :one
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, created_at, updated_at
FROM workspace_websites
WHERE id = $1 AND deleted_at IS NULL;

-- name: ListWebsitesByUser :many
SELECT
    id, user_id, team_id, name, domain, share_id, report_timezone, created_at, updated_at
FROM workspace_websites
WHERE user_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;
