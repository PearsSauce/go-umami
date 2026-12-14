-- +goose Up
CREATE TABLE IF NOT EXISTS iam_api_keys (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    name VARCHAR(100) NOT NULL,
    key_prefix VARCHAR(24) NOT NULL,
    key_hash CHAR(64) NOT NULL UNIQUE,
    scopes TEXT[] NOT NULL,
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_iam_api_keys_user
    ON iam_api_keys (user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS iam_api_keys;
