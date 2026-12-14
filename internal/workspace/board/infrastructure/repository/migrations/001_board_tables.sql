-- +goose Up
-- workspace.board 独占建表：站点级自定义看板与 18 类组件布局配置。
CREATE TABLE IF NOT EXISTS workspace_boards (
    id          UUID PRIMARY KEY,
    website_id  UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    widgets     JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_by  UUID NOT NULL REFERENCES iam_users(id) ON DELETE RESTRICT,
    created_at  TIMESTAMPTZ NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workspace_boards_site_updated
    ON workspace_boards (website_id, updated_at DESC);

-- +goose Down
DROP TABLE IF EXISTS workspace_boards;
