-- +goose Up
-- 条件启用 TimescaleDB 超表与 7 天后 Hypercore 列存压缩（规范 §8.2）。
-- 在未安装 timescaledb 扩展的裸 PostgreSQL 18 环境（如本机单测）下安全跳过，保持双环境一致迁移。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb') THEN
        PERFORM create_hypertable(
            'ingest_website_events',
            'created_at',
            chunk_time_interval => INTERVAL '1 day',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
        BEGIN
            ALTER TABLE ingest_website_events SET (
                timescaledb.compress,
                timescaledb.compress_segmentby = 'website_id',
                timescaledb.compress_orderby = 'created_at DESC, session_seq ASC'
            );
            PERFORM add_compression_policy(
                'ingest_website_events',
                INTERVAL '7 days',
                if_not_exists => TRUE
            );
        EXCEPTION
            WHEN feature_not_supported OR undefined_function THEN
                RAISE NOTICE 'skipping timescaledb compression on ingest_website_events: %', SQLERRM;
        END;
    END IF;
END
$$;

-- +goose Down
-- 超表转换在 PostgreSQL 中不可逆回退，保留空 Down 段避免破坏既有数据。
SELECT 1;
