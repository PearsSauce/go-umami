-- 容器首次初始化 PostgreSQL 18 / TimescaleDB 扩展。
-- roaringbitmap 扩展在 timescaledb-ha 镜像中按需启用，若镜像未预装则保留优雅提示不中断初始化。
CREATE EXTENSION IF NOT EXISTS timescaledb;

DO $$
BEGIN
    CREATE EXTENSION IF NOT EXISTS roaringbitmap;
EXCEPTION
    WHEN undefined_file THEN
        RAISE NOTICE 'roaringbitmap extension not installed; Go roaring bitmap BYTEA storage remains active';
END $$;
