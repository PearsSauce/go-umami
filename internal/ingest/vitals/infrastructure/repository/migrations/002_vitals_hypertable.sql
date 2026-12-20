-- +goose Up
-- 将 ingest_web_vitals 主键扩展为包含分区时间列 created_at，满足 TimescaleDB 超表唯一约束要求；
-- 具备 timescaledb 扩展时按 7 天分块启用超表与 7 天后列存压缩。
ALTER TABLE ingest_web_vitals
    DROP CONSTRAINT IF EXISTS ingest_web_vitals_pkey;

ALTER TABLE ingest_web_vitals
    ADD CONSTRAINT ingest_web_vitals_pkey PRIMARY KEY (website_id, created_at, id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb') THEN
        PERFORM create_hypertable(
            'ingest_web_vitals',
            'created_at',
            chunk_time_interval => INTERVAL '7 days',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
        BEGIN
            ALTER TABLE ingest_web_vitals SET (
                timescaledb.compress,
                timescaledb.compress_segmentby = 'website_id, metric_name',
                timescaledb.compress_orderby = 'created_at DESC'
            );
            PERFORM add_compression_policy(
                'ingest_web_vitals',
                INTERVAL '7 days',
                if_not_exists => TRUE
            );
        EXCEPTION
            WHEN feature_not_supported OR undefined_function THEN
                RAISE NOTICE 'skipping timescaledb compression on ingest_web_vitals: %', SQLERRM;
        END;
    END IF;
END
$$;

-- +goose Down
SELECT 1;
