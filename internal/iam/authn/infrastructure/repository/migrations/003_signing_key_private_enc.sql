-- +goose Up
-- 持久化加密 ES256 私钥并约束单活跃签发密钥，保障进程重启与多副本部署下访问令牌跨节点一致验签。
ALTER TABLE iam_signing_keys
    ADD COLUMN IF NOT EXISTS private_key_enc TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_iam_signing_keys_single_active
    ON iam_signing_keys (status)
    WHERE status = 'active';

-- +goose Down
DROP INDEX IF EXISTS idx_iam_signing_keys_single_active;
ALTER TABLE iam_signing_keys
    DROP COLUMN IF EXISTS private_key_enc;
