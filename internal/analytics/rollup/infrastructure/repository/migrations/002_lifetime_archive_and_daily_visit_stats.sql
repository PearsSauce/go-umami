-- +goose Up
-- 1. 扩展站点主时区日精确位图表，补齐访问次数、跳出次数与总停留秒数（每行仅增 24 字节），
--    使明细清理后 6 项核心总览指标仍可 100% 完整展示。
ALTER TABLE analytics_site_tz_uv_daily
    ADD COLUMN IF NOT EXISTS visits BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS bounces BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS total_duration_sec BIGINT NOT NULL DEFAULT 0;

-- 2. 为访次摘要热表补齐首事件真实时间戳，支持跨批次事件增量差分维护日级停留秒数与跳出状态。
ALTER TABLE analytics_visit_summary
    ADD COLUMN IF NOT EXISTS first_event_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

UPDATE analytics_visit_summary
SET first_event_at = ended_at
WHERE first_event_at > ended_at;

-- 3. 站点永久总计归档基线表（每站至多 1 行）：
--    用于承接超期日汇总折叠后的永久累计 PV / 精确 UV 位图 / 事件 / 访问 / 跳出 / 停留秒数；
--    数据保留期 GC 永不删除该表，仅在显式重置站点数据或站点级联删除时清空。
CREATE TABLE IF NOT EXISTS analytics_site_archive_totals (
    website_id UUID PRIMARY KEY REFERENCES workspace_websites(id) ON DELETE CASCADE,
    first_day DATE NOT NULL,
    archived_before_day DATE NOT NULL,
    uv_bm BYTEA NOT NULL DEFAULT ''::bytea,
    pageviews BIGINT NOT NULL DEFAULT 0,
    events BIGINT NOT NULL DEFAULT 0,
    visits BIGINT NOT NULL DEFAULT 0,
    bounces BIGINT NOT NULL DEFAULT 0,
    total_duration_sec BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS analytics_site_archive_totals;

ALTER TABLE analytics_visit_summary
    DROP COLUMN IF EXISTS first_event_at;

ALTER TABLE analytics_site_tz_uv_daily
    DROP COLUMN IF EXISTS total_duration_sec,
    DROP COLUMN IF EXISTS bounces,
    DROP COLUMN IF EXISTS visits;
