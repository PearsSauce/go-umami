-- +goose Up
-- 泳道 1 扩展：Core Web Vitals 性能指标落库表（由 ingest.vitals 独占建表与写入）。
CREATE TABLE IF NOT EXISTS ingest_web_vitals (
    id              UUID PRIMARY KEY,
    website_id      UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    session_id      UUID NOT NULL,
    url_path        TEXT NOT NULL DEFAULT '/',
    metric_name     TEXT NOT NULL CHECK (metric_name IN ('LCP', 'INP', 'CLS', 'FCP', 'TTFB')),
    metric_value    DOUBLE PRECISION NOT NULL CHECK (metric_value >= 0),
    rating          TEXT NOT NULL CHECK (rating IN ('good', 'needs-improvement', 'poor')),
    navigation_type TEXT NOT NULL DEFAULT 'navigate',
    device          TEXT NOT NULL DEFAULT 'desktop',
    browser         TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ingest_web_vitals_site_metric_time
    ON ingest_web_vitals (website_id, metric_name, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_ingest_web_vitals_site_url_time
    ON ingest_web_vitals (website_id, url_path, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS ingest_web_vitals;
