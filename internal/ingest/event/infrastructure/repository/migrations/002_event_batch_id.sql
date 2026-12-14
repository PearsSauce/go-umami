-- +goose Up
-- 2026-12-14 定案：为泳道 1 事件行补齐 batch_id 归属列，使 analytics.rollup 按已提交安全 batch_id 精确消费，
-- 杜绝并发批刷时间窗重叠导致的 pageviews 重复累加，同时遵守通则 §7.2 不回改已提交 001 迁移。
ALTER TABLE ingest_website_events
    ADD COLUMN IF NOT EXISTS batch_id BIGINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_ingest_website_events_batch
    ON ingest_website_events (website_id, batch_id)
    WHERE batch_id > 0;

-- +goose Down
DROP INDEX IF EXISTS idx_ingest_website_events_batch;
ALTER TABLE ingest_website_events DROP COLUMN IF EXISTS batch_id;
