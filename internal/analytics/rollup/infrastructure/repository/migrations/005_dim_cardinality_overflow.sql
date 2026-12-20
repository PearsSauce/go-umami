-- +goose Up
-- 记录单站单小时高基数维度触达上限的溢出标记：
-- 1. 阻断扫描器随机路径或异常长尾值打爆 analytics_dim_uv_hourly 行数；
-- 2. analytics.overview 在单维等值筛选命中溢出窗口时透明回落 RouteHypercoreExact，保障精确 UV 误差恒为 0。
CREATE TABLE IF NOT EXISTS analytics_dim_hourly_overflow (
    website_id UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    utc_hour TIMESTAMPTZ NOT NULL,
    dim_type SMALLINT NOT NULL CHECK (dim_type BETWEEN 1 AND 13),
    overflow_events BIGINT NOT NULL DEFAULT 0,
    marked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (website_id, utc_hour, dim_type)
);

CREATE INDEX IF NOT EXISTS idx_analytics_dim_hourly_overflow_lookup
    ON analytics_dim_hourly_overflow (website_id, dim_type, utc_hour);

-- +goose Down
DROP TABLE IF EXISTS analytics_dim_hourly_overflow;
