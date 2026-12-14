-- +goose Up
-- 1. 站点主报表时区日精确位图表（覆盖 >=95% 日常查询，天然对齐含 DST 的自然日）。
CREATE TABLE IF NOT EXISTS analytics_site_tz_uv_daily (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    report_timezone VARCHAR(64) NOT NULL,
    local_day DATE NOT NULL,
    uv_bm BYTEA NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    events BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (website_id, local_day)
);

-- 2. 全量 UTC 小时精确位图表（保留 1–2 年，支撑跨整点时区总 UV 边界拼接、按日时序与留存）。
CREATE TABLE IF NOT EXISTS analytics_cagg_uv_hourly (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    utc_hour TIMESTAMPTZ NOT NULL,
    uv_bm BYTEA NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    events BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (website_id, utc_hour)
);

-- 3. 维度 UTC 小时精确位图表（分层热留存近 90 天；支持单会话/事件等值维跨时区精确聚合）。
CREATE TABLE IF NOT EXISTS analytics_dim_uv_hourly (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    utc_hour TIMESTAMPTZ NOT NULL,
    dim_type SMALLINT NOT NULL CHECK (dim_type BETWEEN 1 AND 13),
    dim_value TEXT NOT NULL,
    uv_bm BYTEA NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (website_id, utc_hour, dim_type, dim_value)
);

CREATE INDEX IF NOT EXISTS idx_analytics_dim_uv_hourly_lookup
    ON analytics_dim_uv_hourly (website_id, dim_type, dim_value, utc_hour);

-- 4. 访问摘要热表（fillfactor=80 且热更新列不建二级索引，保障 PostgreSQL HOT 更新）。
CREATE TABLE IF NOT EXISTS analytics_visit_summary (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    started_at TIMESTAMPTZ NOT NULL,
    visit_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    ended_at TIMESTAMPTZ NOT NULL,
    pageviews INTEGER NOT NULL DEFAULT 1,
    entry_path VARCHAR(500) NOT NULL,
    exit_path VARCHAR(500) NOT NULL,
    PRIMARY KEY (website_id, started_at, visit_id)
) WITH (fillfactor = 80);

-- +goose Down
DROP TABLE IF EXISTS analytics_visit_summary;
DROP TABLE IF EXISTS analytics_dim_uv_hourly;
DROP TABLE IF EXISTS analytics_cagg_uv_hourly;
DROP TABLE IF EXISTS analytics_site_tz_uv_daily;
