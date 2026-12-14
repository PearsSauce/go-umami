-- +goose Up
CREATE TABLE IF NOT EXISTS ingest_replay_sessions (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id UUID NOT NULL,
    entry_url VARCHAR(500) NOT NULL DEFAULT '/',
    started_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ NOT NULL,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    chunk_count INTEGER NOT NULL DEFAULT 0,
    event_count INTEGER NOT NULL DEFAULT 0,
    total_bytes BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (website_id, session_id)
);

CREATE INDEX IF NOT EXISTS idx_ingest_replay_sessions_time
    ON ingest_replay_sessions (website_id, started_at DESC);

CREATE TABLE IF NOT EXISTS ingest_replay_chunks (
    id UUID PRIMARY KEY,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id UUID NOT NULL,
    chunk_index INTEGER NOT NULL,
    object_key TEXT NOT NULL,
    byte_offset BIGINT NOT NULL,
    byte_length BIGINT NOT NULL,
    event_count INTEGER NOT NULL DEFAULT 0,
    encoding VARCHAR(16) NOT NULL DEFAULT 'gzip',
    started_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ingest_replay_chunks_session
    ON ingest_replay_chunks (website_id, session_id, chunk_index ASC, started_at ASC);

CREATE TABLE IF NOT EXISTS ingest_heatmap_clicks (
    id UUID PRIMARY KEY,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    url_path VARCHAR(500) NOT NULL,
    rx DOUBLE PRECISION NOT NULL,
    ry DOUBLE PRECISION NOT NULL,
    page_w INTEGER NOT NULL,
    page_h INTEGER NOT NULL,
    viewport_w INTEGER NOT NULL,
    viewport_h INTEGER NOT NULL,
    selector VARCHAR(300) NOT NULL DEFAULT '',
    el_rel_x DOUBLE PRECISION NOT NULL DEFAULT 0,
    el_rel_y DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ingest_heatmap_clicks_lookup
    ON ingest_heatmap_clicks (website_id, url_path, created_at DESC);

CREATE TABLE IF NOT EXISTS ingest_heatmap_snapshots (
    id UUID PRIMARY KEY,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    url_path VARCHAR(500) NOT NULL,
    page_w INTEGER NOT NULL,
    page_h INTEGER NOT NULL,
    viewport_w INTEGER NOT NULL,
    viewport_h INTEGER NOT NULL,
    object_key TEXT NOT NULL,
    byte_length BIGINT NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (website_id, url_path)
);

-- +goose Down
DROP TABLE IF EXISTS ingest_heatmap_snapshots;
DROP TABLE IF EXISTS ingest_heatmap_clicks;
DROP TABLE IF EXISTS ingest_replay_chunks;
DROP TABLE IF EXISTS ingest_replay_sessions;
