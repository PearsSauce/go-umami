-- name: CreateSession :exec
INSERT INTO iam_sessions (
    session_no, principal_id, client_id, refresh_hash, expires_at, last_used_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $6
);

-- name: IsActiveSessionFor :one
SELECT EXISTS (
    SELECT 1
    FROM iam_sessions
    WHERE session_no = $1
      AND principal_id = $2
      AND client_id = $3
      AND revoked_at IS NULL
      AND expires_at > $4
) AS active;

-- name: GetSessionForRefresh :one
SELECT
    session_no, principal_id, client_id, refresh_hash, expires_at, revoked_at
FROM iam_sessions
WHERE session_no = $1
  AND principal_id = $2
  AND client_id = $3;

-- name: RotateRefreshCAS :one
UPDATE iam_sessions
SET refresh_hash = $4,
    last_used_at = $5
WHERE session_no = $1
  AND principal_id = $2
  AND client_id = $3
  AND refresh_hash = $6
  AND revoked_at IS NULL
  AND expires_at > $5
RETURNING session_no;

-- name: RevokeSession :exec
UPDATE iam_sessions
SET revoked_at = $4
WHERE session_no = $1
  AND principal_id = $2
  AND client_id = $3
  AND revoked_at IS NULL;

-- name: RevokeAllSessionsByPrincipal :exec
UPDATE iam_sessions
SET revoked_at = $2
WHERE principal_id = $1
  AND revoked_at IS NULL;

-- name: RevokeOtherSessionsByPrincipal :exec
UPDATE iam_sessions
SET revoked_at = $3
WHERE principal_id = $1
  AND session_no <> $2
  AND revoked_at IS NULL;

-- name: InsertAuthAudit :exec
INSERT INTO iam_auth_audit (
    id, principal_id, identifier_hash, action, outcome, reason, masked_ip, user_agent, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);
