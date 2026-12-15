-- +goose Up
-- 扩展用户主表以持久化从青桔通行证（OIDC）同步的昵称、邮箱、邮箱验证状态与头像地址，
-- 确保个人设置、侧边栏与用户管理列表无需跨表联查即可呈现最新资料。
ALTER TABLE iam_users
    ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS email TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS email_verified BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS avatar_url TEXT NOT NULL DEFAULT '';

-- 幂等回填已存在外部身份绑定的历史用户，使既有绑定账号无需重新绑定即可显示最新资料。
UPDATE iam_users u
SET display_name = CASE WHEN i.display_name <> '' THEN i.display_name ELSE u.display_name END,
    email = CASE WHEN i.email <> '' THEN i.email ELSE u.email END,
    email_verified = CASE WHEN i.email <> '' THEN i.email_verified ELSE u.email_verified END,
    avatar_url = CASE WHEN i.avatar_url <> '' THEN i.avatar_url ELSE u.avatar_url END,
    updated_at = NOW()
FROM iam_user_identities i
WHERE i.user_id = u.id;

-- +goose Down
ALTER TABLE iam_users
    DROP COLUMN IF EXISTS avatar_url,
    DROP COLUMN IF EXISTS email_verified,
    DROP COLUMN IF EXISTS email,
    DROP COLUMN IF EXISTS display_name;
