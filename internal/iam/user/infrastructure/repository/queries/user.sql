-- name: CreateUser :exec
INSERT INTO iam_users (
    id, username, password_hash, role, disabled, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
);

-- name: GetUserByUsername :one
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at
FROM iam_users
WHERE username = $1;

-- name: GetUserByID :one
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at
FROM iam_users
WHERE id = $1;

-- name: ListUsersByIDs :many
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at
FROM iam_users
WHERE id = ANY($1::uuid[]);

-- name: ListUsers :many
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at
FROM iam_users
WHERE ($1::text = '' OR username ILIKE '%' || $1::text || '%')
ORDER BY created_at DESC, username ASC
LIMIT $2 OFFSET $3;

-- name: CountUsers :one
SELECT COUNT(*)
FROM iam_users
WHERE ($1::text = '' OR username ILIKE '%' || $1::text || '%');

-- name: CountActiveAdmins :one
SELECT COUNT(*)
FROM iam_users
WHERE role = 'admin' AND disabled = FALSE;

-- name: UpdateUserAdminFields :one
UPDATE iam_users
SET role = $2,
    disabled = $3,
    updated_at = $4
WHERE id = $1
RETURNING id, username, password_hash, role, disabled, created_at, updated_at;

-- name: UpdateUserPasswordHash :exec
UPDATE iam_users
SET password_hash = $2,
    updated_at = $3
WHERE id = $1;

-- name: DeleteUserByID :execrows
DELETE FROM iam_users
WHERE id = $1;
