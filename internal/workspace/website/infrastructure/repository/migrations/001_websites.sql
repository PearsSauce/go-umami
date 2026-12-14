-- +goose Up
CREATE TABLE IF NOT EXISTS workspace_websites (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    team_id UUID REFERENCES iam_teams(id) ON DELETE SET NULL,
    name VARCHAR(100) NOT NULL,
    domain VARCHAR(500) NOT NULL,
    share_id VARCHAR(50) UNIQUE,
    report_timezone VARCHAR(64) NOT NULL DEFAULT 'UTC',
    reset_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_workspace_websites_user_id ON workspace_websites(user_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_workspace_websites_team_id ON workspace_websites(team_id) WHERE deleted_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS workspace_websites;
