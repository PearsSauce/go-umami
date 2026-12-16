-- name: CreateAPIKey :exec
INSERT INTO iam_api_keys (
    id, user_id, name, key_prefix, key_hash, scopes, expires_at, created_at, website_ids
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: GetActiveAPIKeyByHash :one
SELECT
    id, user_id, name, key_prefix, key_hash, scopes, expires_at, revoked_at, created_at, website_ids
FROM iam_api_keys
WHERE key_hash = $1
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > $2);

-- name: ListAPIKeysByUser :many
SELECT
    id, user_id, name, key_prefix, key_hash, scopes, expires_at, revoked_at, created_at, website_ids
FROM iam_api_keys
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: RevokeAPIKey :execrows
UPDATE iam_api_keys
SET revoked_at = $3
WHERE id = $1
  AND user_id = $2
  AND revoked_at IS NULL;
