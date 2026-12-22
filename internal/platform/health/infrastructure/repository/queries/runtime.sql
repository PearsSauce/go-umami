-- name: ProcessingBacklog :one
-- 汇总积压按实际接收批次的时间计算，避免历史导入污染告警。
SELECT
  count(*)::bigint AS batches,
  COALESCE(extract(epoch FROM now() - min(w.created_at)),0)::bigint AS rollup_seconds,
  (SELECT count(*) FROM analytics_daily_backfill WHERE pending)::bigint AS backfills,
  (SELECT COALESCE(extract(epoch FROM now() - min(queued_at)),0)::bigint FROM analytics_daily_backfill WHERE pending) AS backfill_seconds,
  pg_current_wal_lsn()::text AS primary_lsn,
  (to_regclass('timescaledb_information.job_stats') IS NOT NULL)::boolean AS timescale
FROM ingest_batch_watermark w WHERE NOT w.processed;

-- name: FailedCompressionJobs :one
SELECT count(*)::bigint
FROM timescaledb_information.jobs j
JOIN timescaledb_information.job_stats s ON s.job_id=j.job_id
WHERE j.hypertable_schema=current_schema() AND j.proc_name='policy_compression'
  AND j.hypertable_name IN ('ingest_website_events','ingest_web_vitals','ingest_error_events')
  AND s.last_run_status='Failed';

-- name: ReplicaLagSeconds :one
-- 空闲主库没有新的提交，已追平 LSN 的副本应始终显示零延迟。
SELECT CASE WHEN NOT pg_is_in_recovery() OR pg_last_wal_replay_lsn() >= sqlc.arg(primary_lsn)::text::pg_lsn THEN 0
            ELSE COALESCE(extract(epoch FROM now()-pg_last_xact_replay_timestamp()),-1) END::bigint AS lag_seconds;
