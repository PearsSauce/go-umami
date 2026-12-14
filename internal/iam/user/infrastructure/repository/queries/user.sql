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
