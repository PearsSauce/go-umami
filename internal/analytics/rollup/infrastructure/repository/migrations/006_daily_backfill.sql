-- +goose Up
-- 旧版本对非整点站点不生成日行。迁移只登记待修复站点，后台按当地自然日推进。
CREATE TABLE analytics_daily_backfill (
    website_id UUID PRIMARY KEY REFERENCES workspace_websites(id) ON DELETE CASCADE,
    next_at TIMESTAMPTZ NOT NULL DEFAULT '0001-01-01 00:00:00+00',
    pending BOOLEAN NOT NULL DEFAULT TRUE,
    history_gap BOOLEAN NOT NULL DEFAULT FALSE
);

INSERT INTO analytics_daily_backfill (website_id)
SELECT w.id
FROM workspace_websites w
-- 使用数据库已知的时区名称，兼容旧配置中仅 Go 支持的 Local。
LEFT JOIN pg_timezone_names z ON z.name = w.report_timezone
WHERE w.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM analytics_site_archive_totals a WHERE a.website_id = w.id)
  AND (EXISTS (SELECT 1 FROM analytics_cagg_uv_hourly h WHERE h.website_id = w.id)
    OR EXISTS (SELECT 1 FROM ingest_website_events e WHERE e.website_id = w.id))
  AND (NOT EXISTS (SELECT 1 FROM analytics_site_tz_uv_daily d WHERE d.website_id = w.id)
    OR EXTRACT(MINUTE FROM (date_trunc('year', CURRENT_TIMESTAMP AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AT TIME ZONE z.name)) <> 0
    OR EXTRACT(MINUTE FROM ((date_trunc('year', CURRENT_TIMESTAMP AT TIME ZONE 'UTC') + INTERVAL '6 months') AT TIME ZONE 'UTC' AT TIME ZONE z.name)) <> 0)
ON CONFLICT (website_id) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS analytics_daily_backfill;
