-- name: UpsertReplaySession :exec
INSERT INTO ingest_replay_sessions (
    website_id, session_id, entry_url, started_at, ended_at, duration_ms, chunk_count, event_count, total_bytes, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
ON CONFLICT (website_id, session_id) DO UPDATE
SET
    started_at  = LEAST(ingest_replay_sessions.started_at, EXCLUDED.started_at),
    ended_at    = GREATEST(ingest_replay_sessions.ended_at, EXCLUDED.ended_at),
    duration_ms = GREATEST(
        0,
        (EXTRACT(EPOCH FROM (GREATEST(ingest_replay_sessions.ended_at, EXCLUDED.ended_at) - LEAST(ingest_replay_sessions.started_at, EXCLUDED.started_at))) * 1000)::bigint
    ),
    chunk_count = ingest_replay_sessions.chunk_count + EXCLUDED.chunk_count,
    event_count = ingest_replay_sessions.event_count + EXCLUDED.event_count,
    total_bytes = ingest_replay_sessions.total_bytes + EXCLUDED.total_bytes,
    updated_at  = EXCLUDED.updated_at;

-- name: InsertReplayChunk :exec
INSERT INTO ingest_replay_chunks (
    id, website_id, session_id, chunk_index, object_key, byte_offset, byte_length, event_count, encoding, started_at, ended_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
);

-- name: InsertHeatmapClick :exec
INSERT INTO ingest_heatmap_clicks (
    id, website_id, url_path, rx, ry, page_w, page_h, viewport_w, viewport_h, selector, el_rel_x, el_rel_y, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
);

-- name: UpsertHeatmapSnapshot :exec
INSERT INTO ingest_heatmap_snapshots (
    id, website_id, url_path, page_w, page_h, viewport_w, viewport_h, object_key, byte_length, captured_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
ON CONFLICT (website_id, url_path) DO UPDATE
SET
    id          = EXCLUDED.id,
    page_w      = EXCLUDED.page_w,
    page_h      = EXCLUDED.page_h,
    viewport_w  = EXCLUDED.viewport_w,
    viewport_h  = EXCLUDED.viewport_h,
    object_key  = EXCLUDED.object_key,
    byte_length = EXCLUDED.byte_length,
    captured_at = EXCLUDED.captured_at;

-- name: DeleteReplayChunksBySiteReturningKeys :many
DELETE FROM ingest_replay_chunks
WHERE website_id = $1
RETURNING object_key;

-- name: DeleteReplaySessionsBySite :execrows
DELETE FROM ingest_replay_sessions
WHERE website_id = $1;

-- name: DeleteHeatmapClicksBySite :execrows
DELETE FROM ingest_heatmap_clicks
WHERE website_id = $1;

-- name: DeleteHeatmapSnapshotsBySiteReturningKeys :many
DELETE FROM ingest_heatmap_snapshots
WHERE website_id = $1
RETURNING object_key;

-- name: ListStillReferencedReplayObjectKeys :many
SELECT DISTINCT object_key
FROM ingest_replay_chunks
WHERE object_key = ANY($1::text[]);

-- name: DeleteExpiredReplayChunksReturningKeys :many
DELETE FROM ingest_replay_chunks
WHERE ended_at < $1
RETURNING object_key;

-- name: DeleteExpiredReplaySessions :execrows
DELETE FROM ingest_replay_sessions
WHERE ended_at < $1;

-- name: DeleteExpiredHeatmapClicks :execrows
DELETE FROM ingest_heatmap_clicks
WHERE created_at < $1;

-- name: DeleteExpiredHeatmapSnapshotsReturningKeys :many
DELETE FROM ingest_heatmap_snapshots
WHERE captured_at < $1
RETURNING object_key;
