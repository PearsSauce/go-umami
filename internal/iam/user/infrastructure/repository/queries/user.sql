-- name: CreateUser :exec
INSERT INTO iam_users (
    id, username, password_hash, role, disabled, display_name, email, email_verified, avatar_url, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
);

-- name: GetUserByUsername :one
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url
FROM iam_users
WHERE username = $1;

-- name: ListUsersByEmail :many
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url
FROM iam_users
WHERE LOWER(email) = LOWER($1)
ORDER BY created_at ASC
LIMIT 2;

-- name: GetUserByID :one
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url
FROM iam_users
WHERE id = $1;

-- name: ListUsersByIDs :many
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url
FROM iam_users
WHERE id = ANY($1::uuid[]);

-- name: ListUsers :many
SELECT
    id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url
FROM iam_users
WHERE (
    $1::text = ''
    OR username ILIKE '%' || $1::text || '%'
    OR display_name ILIKE '%' || $1::text || '%'
    OR email ILIKE '%' || $1::text || '%'
)
ORDER BY created_at DESC, username ASC
LIMIT $2 OFFSET $3;

-- name: CountUsers :one
SELECT COUNT(*)
FROM iam_users
WHERE (
    $1::text = ''
    OR username ILIKE '%' || $1::text || '%'
    OR display_name ILIKE '%' || $1::text || '%'
    OR email ILIKE '%' || $1::text || '%'
);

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
RETURNING id, username, password_hash, role, disabled, created_at, updated_at, display_name, email, email_verified, avatar_url;

-- name: UpdateUserPasswordHash :exec
UPDATE iam_users
SET password_hash = $2,
    updated_at = $3
WHERE id = $1;

-- name: UpdateUserRole :exec
UPDATE iam_users
SET role = $2,
    updated_at = $3
WHERE id = $1;

-- name: UpdateUserProfile :exec
UPDATE iam_users
SET display_name = CASE WHEN $2::text <> '' THEN $2::text ELSE display_name END,
    email = CASE WHEN $3::text <> '' THEN $3::text ELSE email END,
    email_verified = CASE WHEN $3::text <> '' THEN $4::boolean ELSE email_verified END,
    avatar_url = CASE WHEN $5::text <> '' THEN $5::text ELSE avatar_url END,
    updated_at = $6
WHERE id = $1;

-- name: DeleteUserByID :execrows
DELETE FROM iam_users
WHERE id = $1;

-- name: GetUserIdentityBySubject :one
SELECT
    id, user_id, provider, issuer, subject, email, email_verified, display_name, avatar_url, created_at, updated_at
FROM iam_user_identities
WHERE provider = $1
  AND issuer = $2
  AND subject = $3;

-- name: ListUserIdentitiesByUserID :many
SELECT
    id, user_id, provider, issuer, subject, email, email_verified, display_name, avatar_url, created_at, updated_at
FROM iam_user_identities
WHERE user_id = $1
ORDER BY created_at ASC;

-- name: CreateUserIdentity :exec
INSERT INTO iam_user_identities (
    id, user_id, provider, issuer, subject, email, email_verified, display_name, avatar_url, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
);

-- name: UpdateUserIdentityProfile :exec
UPDATE iam_user_identities
SET email = $4,
    email_verified = $5,
    display_name = $6,
    avatar_url = $7,
    updated_at = $8
WHERE provider = $1
  AND issuer = $2
  AND subject = $3;

-- name: DeleteUserIdentityByProvider :execrows
DELETE FROM iam_user_identities
WHERE user_id = $1
  AND provider = $2;
