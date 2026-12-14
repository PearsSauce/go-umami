-- +goose Up
-- 1:1 规范 session_seq 映射表，引用 workspace_websites 保证建表依赖顺序由 cmd/ddlcheck 守护。
CREATE TABLE IF NOT EXISTS ingest_session_seq (
    salt_period DATE NOT NULL,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (salt_period, website_id, session_id)
);

-- 每站单调递增序列状态表，用于在批刷事务内安全预分配连续 32 位 session_seq。
CREATE TABLE IF NOT EXISTS ingest_site_seq_counter (
    website_id UUID PRIMARY KEY REFERENCES workspace_websites(id) ON DELETE CASCADE,
    last_seq INTEGER NOT NULL DEFAULT 0
);

-- 泳道 1 核心事件表（对齐 Umami v3.5.1 字段集）。
CREATE TABLE IF NOT EXISTS ingest_website_events (
    event_id UUID NOT NULL,
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    visit_id UUID NOT NULL,
    event_type SMALLINT NOT NULL DEFAULT 1 CHECK (event_type IN (1, 2)),
    url_path VARCHAR(500) NOT NULL,
    url_query VARCHAR(500) NOT NULL DEFAULT '',
    referrer_path VARCHAR(500) NOT NULL DEFAULT '',
    referrer_query VARCHAR(500) NOT NULL DEFAULT '',
    referrer_domain VARCHAR(500),
    page_title VARCHAR(500) NOT NULL DEFAULT '',
    hostname VARCHAR(100) NOT NULL DEFAULT '',
    browser VARCHAR(40) NOT NULL DEFAULT '',
    os VARCHAR(40) NOT NULL DEFAULT '',
    device VARCHAR(20) NOT NULL DEFAULT '',
    screen VARCHAR(20) NOT NULL DEFAULT '',
    language VARCHAR(35) NOT NULL DEFAULT '',
    country CHAR(2),
    utm_source VARCHAR(255),
    utm_medium VARCHAR(255),
    utm_campaign VARCHAR(255),
    event_name VARCHAR(50),
    props JSONB,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (website_id, created_at, event_id)
);

CREATE INDEX IF NOT EXISTS idx_ingest_website_events_site_time
    ON ingest_website_events (website_id, created_at DESC);

-- xid8 安全水位表，防 BIGSERIAL 跳批（规范 §8.4）。
CREATE TABLE IF NOT EXISTS ingest_batch_watermark (
    batch_id BIGSERIAL PRIMARY KEY,
    commit_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    event_count INTEGER NOT NULL,
    min_created_at TIMESTAMPTZ NOT NULL,
    max_created_at TIMESTAMPTZ NOT NULL,
    processed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ingest_batch_watermark_unprocessed
    ON ingest_batch_watermark (commit_xid)
    WHERE NOT processed;

-- +goose Down
DROP TABLE IF EXISTS ingest_batch_watermark;
DROP TABLE IF EXISTS ingest_website_events;
DROP TABLE IF EXISTS ingest_site_seq_counter;
DROP TABLE IF EXISTS ingest_session_seq;
