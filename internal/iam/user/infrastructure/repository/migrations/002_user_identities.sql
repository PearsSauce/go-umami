-- +goose Up
-- 外部身份绑定表：以 (provider, issuer, subject) 为唯一主关联键，禁止以可变 email 或昵称充当身份主键。
CREATE TABLE IF NOT EXISTS iam_user_identities (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    provider VARCHAR(32) NOT NULL,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    email_verified BOOLEAN NOT NULL DEFAULT FALSE,
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, issuer, subject),
    UNIQUE (user_id, provider, issuer)
);

CREATE INDEX IF NOT EXISTS idx_iam_user_identities_user_id
    ON iam_user_identities (user_id);

-- +goose Down
DROP TABLE IF EXISTS iam_user_identities;
