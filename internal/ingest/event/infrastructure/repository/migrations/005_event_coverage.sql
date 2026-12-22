-- +goose Up
-- 只有实际删过明细的站点才有水位，避免把首次访问之前的静默期视为数据缺口。
CREATE TABLE ingest_event_coverage (
    website_id UUID PRIMARY KEY REFERENCES workspace_websites(id) ON DELETE CASCADE,
    detail_complete_since TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS ingest_event_coverage;
