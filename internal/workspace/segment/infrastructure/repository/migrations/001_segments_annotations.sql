-- +goose Up
CREATE TABLE IF NOT EXISTS workspace_segments (
    id UUID PRIMARY KEY,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    created_by UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('segment', 'cohort')),
    name VARCHAR(100) NOT NULL,
    parameters JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_workspace_segments_site
    ON workspace_segments (website_id, kind, created_at DESC);

CREATE TABLE IF NOT EXISTS workspace_annotations (
    id UUID PRIMARY KEY,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    created_by UUID NOT NULL REFERENCES iam_users(id) ON DELETE CASCADE,
    event_date DATE NOT NULL,
    title VARCHAR(120) NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_workspace_annotations_site_date
    ON workspace_annotations (website_id, event_date DESC);

-- +goose Down
DROP TABLE IF EXISTS workspace_annotations;
DROP TABLE IF EXISTS workspace_segments;
