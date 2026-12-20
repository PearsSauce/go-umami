-- +goose Up
-- 对高频时序汇总表条件启用 TimescaleDB 超表分块，支撑按安全水位整块 drop_chunks 瞬时回收，
-- 不对汇总表开启自动留存策略，确保所有删除严格受未汇总水位、回填闸门与完整覆盖水位控制。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb') THEN
        PERFORM create_hypertable(
            'analytics_dim_uv_hourly',
            'utc_hour',
            chunk_time_interval => INTERVAL '7 days',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
        PERFORM create_hypertable(
            'analytics_cagg_uv_hourly',
            'utc_hour',
            chunk_time_interval => INTERVAL '30 days',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
        PERFORM create_hypertable(
            'analytics_visit_summary',
            'started_at',
            chunk_time_interval => INTERVAL '7 days',
            migrate_data => TRUE,
            if_not_exists => TRUE
        );
    END IF;
END
$$;

-- +goose Down
SELECT 1;
