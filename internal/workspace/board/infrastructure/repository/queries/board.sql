-- name: CreateBoard :one
INSERT INTO workspace_boards (
    id, website_id, name, description, widgets, created_by, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING id, website_id, name, description, widgets, created_by, created_at, updated_at;

-- name: ListBoardsByWebsite :many
SELECT id, website_id, name, description, widgets, created_by, created_at, updated_at
FROM workspace_boards
WHERE website_id = $1
ORDER BY updated_at DESC, created_at DESC;

-- name: FindBoardByID :one
SELECT id, website_id, name, description, widgets, created_by, created_at, updated_at
FROM workspace_boards
WHERE website_id = $1 AND id = $2;

-- name: UpdateBoard :one
UPDATE workspace_boards
SET name = $3,
    description = $4,
    widgets = $5,
    updated_at = $6
WHERE website_id = $1 AND id = $2
RETURNING id, website_id, name, description, widgets, created_by, created_at, updated_at;

-- name: DeleteBoard :execrows
DELETE FROM workspace_boards
WHERE website_id = $1 AND id = $2;
