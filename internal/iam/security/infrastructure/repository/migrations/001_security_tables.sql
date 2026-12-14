-- +goose Up
-- iam.security 独占建表：TOTP 密文因子、一次性恢复码摘要与 Step-Up 二次确认票据（规范 §9.1）。
CREATE TABLE IF NOT EXISTS iam_security_totp (
    user_id           UUID PRIMARY KEY REFERENCES iam_users(id) ON DELETE CASCADE,
    secret_ciphertext BYTEA NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT FALSE,
    enrolled_at       TIMESTAMPTZ NOT NULL,
    verified_at       TIMESTAMPTZ,
    last_used_step    BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS iam_security_recovery_codes (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (user_id, code_hash)
);

CREATE INDEX IF NOT EXISTS idx_iam_security_recovery_user
    ON iam_security_recovery_codes (user_id)
    WHERE used_at IS NULL;

CREATE TABLE IF NOT EXISTS iam_security_stepup_tickets (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    scene       TEXT NOT NULL,
    token_hash  TEXT NOT NULL UNIQUE,
    method      TEXT NOT NULL CHECK (method IN ('totp', 'recovery_code')),
    expires_at  TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_iam_security_stepup_user_scene
    ON iam_security_stepup_tickets (user_id, scene, expires_at DESC);

-- +goose Down
DROP TABLE IF EXISTS iam_security_stepup_tickets;
DROP TABLE IF EXISTS iam_security_recovery_codes;
DROP TABLE IF EXISTS iam_security_totp;
