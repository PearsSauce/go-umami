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

-- name: InsertBatchWatermark :exec
INSERT INTO ingest_batch_watermark (
    website_id, event_count, min_created_at, max_created_at
) VALUES (
    $1, $2, $3, $4
);
