-- +goose Up
-- 将 ingest_error_events 主键扩展为包含分区时间列 occurred_at，满足 TimescaleDB 超表唯一约束要求；
-- 具备 timescaledb 扩展时按 7 天分块启用超表与 7 天后列存压缩。
ALTER TABLE ingest_error_events
    DROP CONSTRAINT IF EXISTS ingest_error_events_pkey;

ALTER TABLE ingest_error_events
    ADD CONSTRAINT ingest_error_events_pkey PRIMARY KEY (website_id, occurred_at, id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb') THEN
        PERFORM create_hypertable(
            'ingest_error_events',
            'occurred_at',
            chunk_time_interval => INTERVAL '7 days',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
        BEGIN
            ALTER TABLE ingest_error_events SET (
                timescaledb.compress,
                timescaledb.compress_segmentby = 'website_id, issue_id',
                timescaledb.compress_orderby = 'occurred_at DESC'
            );
            PERFORM add_compression_policy(
                'ingest_error_events',
                INTERVAL '7 days',
                if_not_exists => TRUE
            );
        EXCEPTION
            WHEN feature_not_supported OR undefined_function THEN
                RAISE NOTICE 'skipping timescaledb compression on ingest_error_events: %', SQLERRM;
        END;
    END IF;
END
$$;

-- +goose Down
SELECT 1;
