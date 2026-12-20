-- name: UpsertTOTPEnrollment :exec
INSERT INTO iam_security_totp (
    user_id, secret_ciphertext, enabled, enrolled_at, verified_at, last_used_step
) VALUES (
    $1, $2, FALSE, $3, NULL, 0
)
ON CONFLICT (user_id) DO UPDATE SET
    secret_ciphertext = EXCLUDED.secret_ciphertext,
    enabled = FALSE,
    enrolled_at = EXCLUDED.enrolled_at,
    verified_at = NULL,
    last_used_step = 0;

-- name: FindTOTPByUser :one
SELECT user_id, secret_ciphertext, enabled, enrolled_at, verified_at, last_used_step
FROM iam_security_totp
WHERE user_id = $1;

-- name: EnableTOTP :execrows
UPDATE iam_security_totp
SET enabled = TRUE,
    verified_at = $2,
    last_used_step = $3
WHERE user_id = $1;

-- name: UpdateTOTPLastStep :execrows
UPDATE iam_security_totp
SET last_used_step = $2
WHERE user_id = $1 AND enabled = TRUE AND last_used_step < $2;

-- name: DeleteTOTPByUser :exec
DELETE FROM iam_security_totp
WHERE user_id = $1;

-- name: DeleteRecoveryCodesByUser :exec
DELETE FROM iam_security_recovery_codes
WHERE user_id = $1;

-- name: InsertRecoveryCode :exec
INSERT INTO iam_security_recovery_codes (id, user_id, code_hash, created_at)
VALUES ($1, $2, $3, $4);

-- name: CountUnusedRecoveryCodes :one
SELECT COUNT(*)::bigint
FROM iam_security_recovery_codes
WHERE user_id = $1 AND used_at IS NULL;

-- name: ConsumeRecoveryCode :execrows
UPDATE iam_security_recovery_codes
SET used_at = $3
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: InsertStepUpTicket :exec
INSERT INTO iam_security_stepup_tickets (
    id, user_id, scene, token_hash, method, expires_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
);

-- name: ConsumeStepUpTicket :execrows
UPDATE iam_security_stepup_tickets
SET consumed_at = $4
WHERE user_id = $1
  AND scene = $2
  AND token_hash = $3
  AND consumed_at IS NULL
  AND expires_at > $4;

-- name: CountExpiredStepUpTickets :one
SELECT COUNT(*)::bigint
FROM iam_security_stepup_tickets
WHERE expires_at < $1
   OR (consumed_at IS NOT NULL AND consumed_at < $1);

-- name: DeleteExpiredStepUpTicketsBatch :execrows
DELETE FROM iam_security_stepup_tickets AS target
WHERE target.id IN (
    SELECT src.id
    FROM iam_security_stepup_tickets AS src
    WHERE src.expires_at < $1
       OR (src.consumed_at IS NOT NULL AND src.consumed_at < $1)
    ORDER BY src.expires_at ASC
    LIMIT $2
);
