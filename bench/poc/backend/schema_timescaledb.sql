-- Phase 0 硬门禁 PoC：TimescaleDB 2.32.3 + PostgreSQL 18.7 + pg_roaringbitmap v1.3.0 生产压测 DDL。
-- 仅在具备 TimescaleDB TSL（如 timescale/timescaledb-ha:pg18）的宿主机上执行。

CREATE EXTENSION IF NOT EXISTS timescaledb;
CREATE EXTENSION IF NOT EXISTS roaringbitmap;

-- 1. 核心事件超表（按天分块，7 天后转 Hypercore 列压缩，按 website_id 分段）。
CREATE TABLE IF NOT EXISTS website_event (
    event_id UUID NOT NULL,
    website_id UUID NOT NULL,
    session_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    visit_id UUID NOT NULL,
    event_type SMALLINT NOT NULL DEFAULT 1,
    url_path TEXT NOT NULL,
    referrer_domain TEXT,
    country CHAR(2),
    browser TEXT,
    os TEXT,
    device TEXT,
    utm_source TEXT,
    props JSONB,
    created_at TIMESTAMPTZ NOT NULL
);

SELECT create_hypertable('website_event', by_range('created_at', INTERVAL '1 day'), if_not_exists => TRUE);

ALTER TABLE website_event SET (
    timescaledb.compress,
    timescaledb.compress_segmentby = 'website_id',
    timescaledb.compress_orderby = 'created_at DESC, session_seq ASC'
);

SELECT add_compression_policy('website_event', INTERVAL '7 days', if_not_exists => TRUE);

-- 2. 按月分区的 1:1 规范 session_seq 映射表（每站预申请连续 32 位整段，单站上限 42.9 亿）。
CREATE TABLE IF NOT EXISTS session_seq_map (
    salt_period DATE NOT NULL,
    website_id UUID NOT NULL,
    session_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (salt_period, website_id, session_id)
) PARTITION BY RANGE (salt_period);

-- 3. xid8 安全水位表（防 BIGSERIAL 跳批，由 Rollup Worker 依 pg_snapshot_xmin 推进）。
CREATE TABLE IF NOT EXISTS batch_watermark (
    batch_id BIGSERIAL PRIMARY KEY,
    commit_xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
    website_id UUID NOT NULL,
    min_created_at TIMESTAMPTZ NOT NULL,
    max_created_at TIMESTAMPTZ NOT NULL,
    processed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_batch_watermark_unprocessed ON batch_watermark (commit_xid) WHERE NOT processed;

-- 4. 访问摘要热表（fillfactor=80 且热更新列不建二级索引，保障 PostgreSQL HOT 更新）。
CREATE TABLE IF NOT EXISTS visit_summary (
    website_id UUID NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    visit_id UUID NOT NULL,
    session_seq INTEGER NOT NULL,
    ended_at TIMESTAMPTZ NOT NULL,
    pageviews INTEGER NOT NULL DEFAULT 1,
    entry_path TEXT NOT NULL,
    exit_path TEXT NOT NULL,
    PRIMARY KEY (website_id, started_at, visit_id)
) WITH (fillfactor = 80);

-- 5. 站点主报表时区日精确位图表（按 website.report_timezone 含 DST 自然日切分，覆盖 >=95% 查询）。
CREATE TABLE IF NOT EXISTS site_tz_uv_daily (
    website_id UUID NOT NULL,
    report_timezone TEXT NOT NULL,
    local_day DATE NOT NULL,
    uv_bm roaringbitmap NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (website_id, local_day)
);

-- 6. 站点主报表时区 13 维日倒排精确位图表。
CREATE TABLE IF NOT EXISTS site_tz_dim_uv_daily (
    website_id UUID NOT NULL,
    local_day DATE NOT NULL,
    dim_type SMALLINT NOT NULL,
    dim_value TEXT NOT NULL,
    uv_bm roaringbitmap NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (website_id, local_day, dim_type, dim_value)
);

-- 7. 全量 UTC 小时精确位图表（保留 1–2 年，支撑跨整点时区总 UV 边界拼接、按日时序与留存）。
CREATE TABLE IF NOT EXISTS cagg_uv_hourly (
    website_id UUID NOT NULL,
    utc_hour TIMESTAMPTZ NOT NULL,
    uv_bm roaringbitmap NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (website_id, utc_hour)
);

SELECT create_hypertable('cagg_uv_hourly', by_range('utc_hour', INTERVAL '30 days'), if_not_exists => TRUE);

-- 8. 13 维 UTC 小时精确位图表（分层热留存近 90 天；超 90 天跨时区筛选回落 Hypercore）。
CREATE TABLE IF NOT EXISTS dim_uv_hourly (
    website_id UUID NOT NULL,
    utc_hour TIMESTAMPTZ NOT NULL,
    dim_type SMALLINT NOT NULL,
    dim_value TEXT NOT NULL,
    uv_bm roaringbitmap NOT NULL,
    pageviews BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (website_id, utc_hour, dim_type, dim_value)
);

SELECT create_hypertable('dim_uv_hourly', by_range('utc_hour', INTERVAL '7 days'), if_not_exists => TRUE);
SELECT add_retention_policy('dim_uv_hourly', INTERVAL '90 days', if_not_exists => TRUE);
