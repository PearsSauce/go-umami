-- +goose Up
-- 2026-12-17 定案：增量补齐三项汇总层可靠性字段与完整覆盖水位表，遵守通则 §7.2 不回改 001/002 迁移：
-- 1. analytics_site_tz_uv_daily.visit_stats_backfilled 标识历史日行访次统计回填完成状态，支撑留存清理前闸门；
-- 2. analytics_dim_uv_hourly.events 补齐单维小时桶自定义事件计数，消除单维筛选 Events 归零失真；
-- 3. analytics_rollup_coverage 持久化维表与小时表的显式完整覆盖起始时间，消除按行清理产生的残缺小时误命中。
ALTER TABLE analytics_site_tz_uv_daily
    ADD COLUMN IF NOT EXISTS visit_stats_backfilled BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE analytics_site_tz_uv_daily
SET visit_stats_backfilled = TRUE
WHERE visits > 0 OR (pageviews = 0 AND events = 0);

ALTER TABLE analytics_dim_uv_hourly
    ADD COLUMN IF NOT EXISTS events BIGINT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS analytics_rollup_coverage (
    id SMALLINT PRIMARY KEY CHECK (id = 1),
    dim_complete_since TIMESTAMPTZ,
    dim_events_complete_since TIMESTAMPTZ,
    hourly_complete_since TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO analytics_rollup_coverage (id, dim_events_complete_since, updated_at)
VALUES (
    1,
    CASE
        WHEN EXISTS (SELECT 1 FROM analytics_dim_uv_hourly LIMIT 1)
            THEN date_trunc('hour', NOW()) + INTERVAL '1 hour'
        ELSE NULL
    END,
    NOW()
)
ON CONFLICT (id) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS analytics_rollup_coverage;

ALTER TABLE analytics_dim_uv_hourly
    DROP COLUMN IF EXISTS events;

ALTER TABLE analytics_site_tz_uv_daily
    DROP COLUMN IF EXISTS visit_stats_backfilled;
