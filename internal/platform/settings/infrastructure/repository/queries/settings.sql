-- name: ListAllSettings :many
SELECT key, value_json, description, updated_at
FROM platform_settings
ORDER BY key ASC;

-- name: UpsertSetting :exec
INSERT INTO platform_settings (key, value_json, description, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (key) DO UPDATE SET
    value_json = EXCLUDED.value_json,
    description = EXCLUDED.description,
    updated_at = EXCLUDED.updated_at;
