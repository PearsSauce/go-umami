-- +goose Up
CREATE TABLE IF NOT EXISTS iam_teams (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    access_code TEXT UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS iam_team_members (
    id UUID PRIMARY KEY,
    team_id UUID NOT NULL REFERENCES iam_teams(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('team-owner', 'team-manager', 'team-member', 'team-view-only')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (team_id, user_id)
);

-- +goose Down
DROP TABLE IF EXISTS iam_team_members;
DROP TABLE IF EXISTS iam_teams;
