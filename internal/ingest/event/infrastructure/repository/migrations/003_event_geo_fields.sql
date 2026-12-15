-- +goose Up
-- 2026-12-15 定案：为泳道 1 事件表扩展省/州、城市与城市级经纬度列，支撑单国省/州热力着色与真实城市访客打点，
-- 仅落库解析后的地理归属而不落库原始客户端 IP（通则 §7.2，不回改 001/002 已提交迁移）。
ALTER TABLE ingest_website_events
    ADD COLUMN IF NOT EXISTS region VARCHAR(100),
    ADD COLUMN IF NOT EXISTS city VARCHAR(100),
    ADD COLUMN IF NOT EXISTS latitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS longitude DOUBLE PRECISION;

-- +goose Down
ALTER TABLE ingest_website_events
    DROP COLUMN IF EXISTS longitude,
    DROP COLUMN IF EXISTS latitude,
    DROP COLUMN IF EXISTS city,
    DROP COLUMN IF EXISTS region;
