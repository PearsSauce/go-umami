-- +goose Up
-- 泳道 3：错误归类与原始堆栈事件表（由 ingest.telemetry 独占建表与写入）。
CREATE TABLE IF NOT EXISTS ingest_error_issues (
    id               UUID PRIMARY KEY,
    website_id       UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    fingerprint      TEXT NOT NULL,
    name             TEXT NOT NULL DEFAULT 'Error',
    message          TEXT NOT NULL DEFAULT '',
    normalized_stack TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'ignored')),
    occurrences      BIGINT NOT NULL DEFAULT 1 CHECK (occurrences >= 1),
    first_seen_at    TIMESTAMPTZ NOT NULL,
    last_seen_at     TIMESTAMPTZ NOT NULL,
    last_url_path    TEXT NOT NULL DEFAULT '/',
    last_release     TEXT NOT NULL DEFAULT '',
    UNIQUE (website_id, fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_ingest_error_issues_site_last
    ON ingest_error_issues (website_id, status, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS ingest_error_events (
    id           UUID PRIMARY KEY,
    issue_id     UUID NOT NULL REFERENCES ingest_error_issues(id) ON DELETE CASCADE,
    website_id   UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id   UUID NOT NULL,
    url_path     TEXT NOT NULL DEFAULT '/',
    name         TEXT NOT NULL DEFAULT 'Error',
    message      TEXT NOT NULL DEFAULT '',
    raw_stack    TEXT NOT NULL DEFAULT '',
    release      TEXT NOT NULL DEFAULT '',
    environment  TEXT NOT NULL DEFAULT 'production',
    browser      TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    device       TEXT NOT NULL DEFAULT '',
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ingest_error_events_issue_time
    ON ingest_error_events (website_id, issue_id, occurred_at DESC);

CREATE INDEX IF NOT EXISTS idx_ingest_error_events_site_time
    ON ingest_error_events (website_id, occurred_at DESC);

-- +goose Down
DROP TABLE IF EXISTS ingest_error_events;
DROP TABLE IF EXISTS ingest_error_issues;
