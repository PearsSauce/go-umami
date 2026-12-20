-- name: CreateSession :exec
INSERT INTO iam_sessions (
    session_no, principal_id, client_id, refresh_hash, expires_at, last_used_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $6
);

-- name: CreateOIDCSession :exec
INSERT INTO iam_sessions (
    session_no, principal_id, client_id, refresh_hash, expires_at, last_used_at, created_at,
    external_provider, external_issuer, external_subject, external_sid, external_refresh_enc
) VALUES (
    $1, $2, $3, $4, $5, $6, $6,
    $7, $8, $9, $10, $11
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

-- name: RevokeSessionReturningExternal :one
UPDATE iam_sessions
SET revoked_at = $4
WHERE session_no = $1
  AND principal_id = $2
  AND client_id = $3
  AND revoked_at IS NULL
RETURNING external_provider, external_issuer, external_refresh_enc;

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

-- name: RevokeSessionsByExternalSID :execrows
UPDATE iam_sessions
SET revoked_at = $4
WHERE external_issuer = $1
  AND external_subject = $2
  AND external_sid = $3
  AND revoked_at IS NULL;

-- name: RevokeSessionsByExternalSIDOnly :execrows
UPDATE iam_sessions
SET revoked_at = $3
WHERE external_issuer = $1
  AND external_sid = $2
  AND revoked_at IS NULL;

-- name: RevokeSessionsByExternalSubject :execrows
UPDATE iam_sessions
SET revoked_at = $3
WHERE external_issuer = $1
  AND external_subject = $2
  AND revoked_at IS NULL;

-- name: InsertOIDCTransaction :exec
INSERT INTO iam_oidc_transactions (
    state_hash, binding_hash, intent, link_user_id, nonce, code_verifier_enc, return_to, expires_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: ConsumeOIDCTransaction :one
UPDATE iam_oidc_transactions
SET consumed_at = $3
WHERE state_hash = $1
  AND binding_hash = $2
  AND consumed_at IS NULL
  AND expires_at > $3
RETURNING state_hash, binding_hash, intent, link_user_id, nonce, code_verifier_enc, return_to, expires_at, created_at;

-- name: DeleteExpiredOIDCTransactions :execrows
DELETE FROM iam_oidc_transactions
WHERE expires_at <= $1;

-- name: ConsumeLogoutJTI :execrows
INSERT INTO iam_oidc_logout_jtis (
    jti, issuer, expires_at, consumed_at
) VALUES (
    $1, $2, $3, $4
)
ON CONFLICT (jti) DO NOTHING;

-- name: DeleteExpiredLogoutJTIs :execrows
DELETE FROM iam_oidc_logout_jtis
WHERE expires_at <= $1;

-- name: InsertAuthAudit :exec
INSERT INTO iam_auth_audit (
    id, principal_id, identifier_hash, action, outcome, reason, masked_ip, user_agent, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
);

-- name: GetActiveSigningKey :one
SELECT kid, public_key_pem, private_key_enc, status, created_at, retired_at
FROM iam_signing_keys
WHERE status = 'active'
ORDER BY created_at DESC
LIMIT 1;

-- name: GetVerifiableSigningKeyByKID :one
SELECT kid, public_key_pem, status
FROM iam_signing_keys
WHERE kid = $1
  AND status IN ('active', 'verify_only');

-- name: InsertSigningKey :exec
INSERT INTO iam_signing_keys (
    kid, public_key_pem, private_key_enc, status, created_at
) VALUES (
    $1, $2, $3, $4, $5
);

-- name: DemoteActiveSigningKeysToVerifyOnly :exec
UPDATE iam_signing_keys
SET status = 'verify_only'
WHERE status = 'active';

-- name: CountExpiredSessions :one
SELECT COUNT(*)::bigint
FROM iam_sessions
WHERE (revoked_at IS NOT NULL AND revoked_at < $1)
   OR expires_at < $1;

-- name: DeleteExpiredSessionsBatch :execrows
DELETE FROM iam_sessions AS target
WHERE target.session_no IN (
    SELECT src.session_no
    FROM iam_sessions AS src
    WHERE (src.revoked_at IS NOT NULL AND src.revoked_at < $1)
       OR src.expires_at < $1
    ORDER BY src.expires_at ASC
    LIMIT $2
);

-- name: CountExpiredAuthAudits :one
SELECT COUNT(*)::bigint
FROM iam_auth_audit
WHERE created_at < $1;

-- name: DeleteExpiredAuthAuditsBatch :execrows
DELETE FROM iam_auth_audit AS target
WHERE target.id IN (
    SELECT src.id
    FROM iam_auth_audit AS src
    WHERE src.created_at < $1
    ORDER BY src.created_at ASC
    LIMIT $2
);
