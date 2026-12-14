-- +goose Up
CREATE TABLE IF NOT EXISTS iam_signing_keys (
    kid VARCHAR(64) PRIMARY KEY,
    public_key_pem TEXT NOT NULL,
    status VARCHAR(16) NOT NULL CHECK (status IN ('active', 'verify_only', 'retired')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    retired_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS iam_sessions (
    session_no VARCHAR(64) PRIMARY KEY,
    principal_id UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    client_id VARCHAR(64) NOT NULL,
    refresh_hash VARCHAR(128) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_iam_sessions_principal_active
    ON iam_sessions (principal_id)
    WHERE revoked_at IS NULL;

-- 失败记账与认证审计流水，严格在主事务外写入（规范 §4.4、§9.1）。
CREATE TABLE IF NOT EXISTS iam_auth_audit (
    id UUID PRIMARY KEY,
    principal_id UUID,
    identifier_hash VARCHAR(64) NOT NULL,
    action VARCHAR(32) NOT NULL CHECK (action IN ('login', 'refresh', 'logout', 'replay_detected')),
    outcome VARCHAR(32) NOT NULL CHECK (outcome IN ('success', 'failed', 'locked', 'revoked')),
    reason VARCHAR(64) NOT NULL DEFAULT '',
    masked_ip VARCHAR(64) NOT NULL DEFAULT '',
    user_agent VARCHAR(256) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_iam_auth_audit_created_at ON iam_auth_audit (created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS iam_auth_audit;
DROP TABLE IF EXISTS iam_sessions;
DROP TABLE IF EXISTS iam_signing_keys;
