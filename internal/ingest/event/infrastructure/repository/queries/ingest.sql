-- name: AllocateSiteSeqBlock :one
INSERT INTO ingest_site_seq_counter (website_id, last_seq)
VALUES ($1, $2)
ON CONFLICT (website_id) DO UPDATE
SET last_seq = ingest_site_seq_counter.last_seq + EXCLUDED.last_seq
RETURNING last_seq;

-- name: LookupSessionSeqBatch :many
SELECT
    session_id, session_seq
FROM ingest_session_seq
WHERE salt_period = $1
  AND website_id = $2
  AND session_id = ANY($3::uuid[]);

-- name: InsertSessionSeqNoOp :exec
INSERT INTO ingest_session_seq (
    salt_period, website_id, session_id, session_seq, created_at
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (salt_period, website_id, session_id) DO NOTHING;

-- name: InsertSessionSeqBatchNoOp :exec
-- 以单次 UNNEST 批量幂等写入新会话映射，消除批刷事务内逐行 INSERT 的 N+1 往返开销（通则 §3.7、§3.8）。
INSERT INTO ingest_session_seq (
    salt_period, website_id, session_id, session_seq, created_at
)
SELECT
    $1::date,
    $2::uuid,
    UNNEST($3::uuid[]),
    UNNEST($4::int4[]),
    $5::timestamptz
ON CONFLICT (salt_period, website_id, session_id) DO NOTHING;

-- name: InsertBatchWatermark :one
INSERT INTO ingest_batch_watermark (
    website_id, event_count, min_created_at, max_created_at
) VALUES (
    $1, $2, $3, $4
)
RETURNING batch_id;

-- name: UpdateBatchWatermarkStats :exec
UPDATE ingest_batch_watermark
SET event_count = $2,
    min_created_at = $3,
    max_created_at = $4
WHERE batch_id = $1;

-- name: DeleteBatchWatermarkByID :exec
DELETE FROM ingest_batch_watermark
WHERE batch_id = $1;

-- name: ClaimSafeWatermarks :many
-- 仅认领 commit_xid 严格小于当前事务快照最小活跃事务号的已提交批次，消除并发事务未提交导致的跳批（规范 §8.4）。
SELECT
    batch_id, website_id, event_count, min_created_at, max_created_at
FROM ingest_batch_watermark
WHERE NOT processed
  AND commit_xid < pg_snapshot_xmin(pg_current_snapshot())
ORDER BY commit_xid ASC, batch_id ASC
LIMIT $1
FOR UPDATE SKIP LOCKED;

-- name: ListEventsByBatchIDs :many
SELECT
    event_id, website_id, session_seq, visit_id, event_type,
    url_path, referrer_domain, country, region, city, browser, os, device,
    utm_source, event_name, created_at
FROM ingest_website_events
WHERE website_id = $1
  AND batch_id = ANY($2::bigint[])
ORDER BY created_at ASC;

-- name: MarkWatermarksProcessed :exec
UPDATE ingest_batch_watermark
SET processed = TRUE
WHERE batch_id = ANY($1::bigint[]);

-- name: DeleteWebsiteEventsBySite :execrows
DELETE FROM ingest_website_events
WHERE website_id = $1;

-- name: DeleteBatchWatermarksBySite :execrows
DELETE FROM ingest_batch_watermark
WHERE website_id = $1;

-- name: DeleteSessionSeqBySite :execrows
DELETE FROM ingest_session_seq
WHERE website_id = $1;

-- name: DeleteSiteSeqCounterBySite :execrows
DELETE FROM ingest_site_seq_counter
WHERE website_id = $1;

-- name: GetMinUnprocessedWatermarkCreatedAt :one
SELECT min_created_at
FROM ingest_batch_watermark
WHERE NOT processed
ORDER BY min_created_at ASC
LIMIT 1;

-- name: CountExpiredWebsiteEvents :one
SELECT COUNT(*)::bigint
FROM ingest_website_events
WHERE created_at < $1;

-- name: CountExpiredSessionSeq :one
SELECT COUNT(*)::bigint
FROM ingest_session_seq
WHERE salt_period < $1;

-- name: DeleteExpiredWebsiteEventsBatch :execrows
DELETE FROM ingest_website_events AS target
WHERE (target.website_id, target.created_at, target.event_id) IN (
    SELECT src.website_id, src.created_at, src.event_id
    FROM ingest_website_events AS src
    WHERE src.created_at < $1
    ORDER BY src.created_at ASC
    LIMIT $2
);

-- name: DeleteExpiredBatchWatermarks :execrows
DELETE FROM ingest_batch_watermark
WHERE processed = TRUE
  AND max_created_at < $1;

-- name: DeleteExpiredSessionSeq :execrows
DELETE FROM ingest_session_seq
WHERE salt_period < $1;

-- name: ComputeDailyVisitStatsForWindow :one
SELECT
    COALESCE(COUNT(*), 0)::bigint AS visits,
    COALESCE(COUNT(*) FILTER (WHERE pv_count <= 1), 0)::bigint AS bounces,
    ROUND(COALESCE(SUM(EXTRACT(EPOCH FROM (max_ts - min_ts))), 0))::bigint AS total_duration_sec
FROM (
    SELECT
        visit_id,
        COUNT(*) FILTER (WHERE event_type = 1) AS pv_count,
        MIN(created_at) AS min_ts,
        MAX(created_at) AS max_ts
    FROM ingest_website_events
    WHERE website_id = $1
      AND created_at >= $2
      AND created_at < $3
    GROUP BY visit_id
) v;
