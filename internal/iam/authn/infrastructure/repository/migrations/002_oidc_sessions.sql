-- +goose Up
-- 扩展会话表以记录外部 OIDC 身份提供方、主体、外部会话 sid 及加密保存的上游 refresh_token，
-- 支撑 OIDC Back-Channel Logout 1.0 即时吊销与本地登出联动吊销上游会话。
ALTER TABLE iam_sessions
    ADD COLUMN IF NOT EXISTS external_provider VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_issuer TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_subject TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_sid VARCHAR(128) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_refresh_enc TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_iam_sessions_external_sid_active
    ON iam_sessions (external_issuer, external_subject, external_sid)
    WHERE revoked_at IS NULL AND external_issuer <> '' AND external_sid <> '';

CREATE INDEX IF NOT EXISTS idx_iam_sessions_external_sub_active
    ON iam_sessions (external_issuer, external_subject)
    WHERE revoked_at IS NULL AND external_issuer <> '' AND external_subject <> '';

-- OIDC 登录与账号绑定一次性事务表：PKCE code_verifier 经 AES-256-GCM 密文存储，回调时按 state 与浏览器绑定原子消费。
CREATE TABLE IF NOT EXISTS iam_oidc_transactions (
    state_hash VARCHAR(64) PRIMARY KEY,
    binding_hash VARCHAR(64) NOT NULL,
    intent VARCHAR(16) NOT NULL CHECK (intent IN ('login', 'link')),
    link_user_id UUID REFERENCES iam_users(id) ON DELETE CASCADE,
    nonce TEXT NOT NULL,
    code_verifier_enc TEXT NOT NULL,
    return_to TEXT NOT NULL DEFAULT '/',
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_iam_oidc_transactions_expires_at
    ON iam_oidc_transactions (expires_at);

-- OIDC Back-Channel Logout 1.0 jti 共享防重放表：依托 PostgreSQL 主键唯一约束实现多副本原子防重放。
CREATE TABLE IF NOT EXISTS iam_oidc_logout_jtis (
    jti VARCHAR(128) PRIMARY KEY,
    issuer TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_iam_oidc_logout_jtis_expires_at
    ON iam_oidc_logout_jtis (expires_at);

ALTER TABLE iam_auth_audit DROP CONSTRAINT IF EXISTS iam_auth_audit_action_check;
ALTER TABLE iam_auth_audit ADD CONSTRAINT iam_auth_audit_action_check
    CHECK (action IN ('login', 'refresh', 'logout', 'replay_detected', 'oidc_login', 'oidc_link', 'oidc_backchannel_logout'));

-- +goose Down
ALTER TABLE iam_auth_audit DROP CONSTRAINT IF EXISTS iam_auth_audit_action_check;
ALTER TABLE iam_auth_audit ADD CONSTRAINT iam_auth_audit_action_check
    CHECK (action IN ('login', 'refresh', 'logout', 'replay_detected'));
DROP TABLE IF EXISTS iam_oidc_logout_jtis;
DROP TABLE IF EXISTS iam_oidc_transactions;
DROP INDEX IF EXISTS idx_iam_sessions_external_sub_active;
DROP INDEX IF EXISTS idx_iam_sessions_external_sid_active;
ALTER TABLE iam_sessions
    DROP COLUMN IF EXISTS external_refresh_enc,
    DROP COLUMN IF EXISTS external_sid,
    DROP COLUMN IF EXISTS external_subject,
    DROP COLUMN IF EXISTS external_issuer,
    DROP COLUMN IF EXISTS external_provider;
