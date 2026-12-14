package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/infrastructure/database"
)

// ExperienceRepo 实现 analytics.experience 只读仓储；所有方法首行走 inTx(ctx)，严禁 import ingest 基础设施。
type ExperienceRepo struct{}

func NewExperienceRepo() *ExperienceRepo {
	return &ExperienceRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *ExperienceRepo) ListReplaySessions(ctx context.Context, websiteID uuid.UUID, limit int32) ([]expdomain.ReplaySessionItem, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := tx.Query(ctx, `
		SELECT website_id, session_id, entry_url, started_at, ended_at, duration_ms, chunk_count, event_count, total_bytes
		FROM ingest_replay_sessions
		WHERE website_id = $1
		ORDER BY started_at DESC
		LIMIT $2
	`, websiteID, limit)
	if err != nil {
		return nil, fmt.Errorf("list replay sessions: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.ReplaySessionItem, 0)
	for rows.Next() {
		var item expdomain.ReplaySessionItem
		if err := rows.Scan(
			&item.WebsiteID, &item.SessionID, &item.EntryURL,
			&item.StartedAt, &item.EndedAt, &item.DurationMs,
			&item.ChunkCount, &item.EventCount, &item.TotalBytes,
		); err != nil {
			return nil, fmt.Errorf("scan replay session: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) ListReplayChunks(ctx context.Context, websiteID, sessionID uuid.UUID) ([]expdomain.ReplayChunkManifest, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id, website_id, session_id, chunk_index, object_key, byte_offset, byte_length, event_count, encoding, started_at, ended_at
		FROM ingest_replay_chunks
		WHERE website_id = $1 AND session_id = $2
		ORDER BY chunk_index ASC, started_at ASC
	`, websiteID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list replay chunks: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.ReplayChunkManifest, 0)
	for rows.Next() {
		var item expdomain.ReplayChunkManifest
		if err := rows.Scan(
			&item.ID, &item.WebsiteID, &item.SessionID, &item.ChunkIndex,
			&item.ObjectKey, &item.ByteOffset, &item.ByteLength,
			&item.EventCount, &item.Encoding, &item.StartedAt, &item.EndedAt,
		); err != nil {
			return nil, fmt.Errorf("scan replay chunk: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) FindReplayChunk(ctx context.Context, websiteID, sessionID, chunkID uuid.UUID) (expdomain.ReplayChunkManifest, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return expdomain.ReplayChunkManifest{}, err
	}
	var item expdomain.ReplayChunkManifest
	err = tx.QueryRow(ctx, `
		SELECT id, website_id, session_id, chunk_index, object_key, byte_offset, byte_length, event_count, encoding, started_at, ended_at
		FROM ingest_replay_chunks
		WHERE id = $1 AND website_id = $2 AND session_id = $3
	`, chunkID, websiteID, sessionID).Scan(
		&item.ID, &item.WebsiteID, &item.SessionID, &item.ChunkIndex,
		&item.ObjectKey, &item.ByteOffset, &item.ByteLength,
		&item.EventCount, &item.Encoding, &item.StartedAt, &item.EndedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return expdomain.ReplayChunkManifest{}, expdomain.ErrChunkNotFound
		}
		return expdomain.ReplayChunkManifest{}, fmt.Errorf("find replay chunk: %w", err)
	}
	return item, nil
}

func (r *ExperienceRepo) ListHeatmapURLs(ctx context.Context, websiteID uuid.UUID) ([]string, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT url_path
		FROM (
			SELECT url_path, MAX(created_at) AS last_seen FROM ingest_heatmap_clicks WHERE website_id = $1 GROUP BY url_path
			UNION
			SELECT url_path, captured_at AS last_seen FROM ingest_heatmap_snapshots WHERE website_id = $1
		) combined
		GROUP BY url_path
		ORDER BY MAX(last_seen) DESC
		LIMIT 50
	`, websiteID)
	if err != nil {
		return nil, fmt.Errorf("list heatmap urls: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) ListHeatmapPoints(ctx context.Context, websiteID uuid.UUID, urlPath string, start, end time.Time, limit int32) ([]expdomain.HeatmapPoint, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := tx.Query(ctx, `
		SELECT
			ROUND(rx::numeric, 3)::double precision AS rx,
			ROUND(ry::numeric, 3)::double precision AS ry,
			MAX(page_w)::int AS page_w,
			MAX(page_h)::int AS page_h,
			MAX(viewport_w)::int AS viewport_w,
			MAX(viewport_h)::int AS viewport_h,
			selector,
			ROUND(AVG(el_rel_x)::numeric, 3)::double precision AS el_rel_x,
			ROUND(AVG(el_rel_y)::numeric, 3)::double precision AS el_rel_y,
			COUNT(*)::bigint AS clicks
		FROM ingest_heatmap_clicks
		WHERE website_id = $1
		  AND url_path = $2
		  AND created_at >= $3
		  AND created_at < $4
		GROUP BY 1, 2, selector
		ORDER BY clicks DESC
		LIMIT $5
	`, websiteID, urlPath, start.UTC(), end.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list heatmap points: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.HeatmapPoint, 0)
	for rows.Next() {
		var pt expdomain.HeatmapPoint
		if err := rows.Scan(
			&pt.RX, &pt.RY, &pt.PageW, &pt.PageH,
			&pt.ViewportW, &pt.ViewportH,
			&pt.Selector, &pt.ElRelX, &pt.ElRelY, &pt.Clicks,
		); err != nil {
			return nil, fmt.Errorf("scan heatmap point: %w", err)
		}
		out = append(out, pt)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) FindLatestHeatmapSnapshot(ctx context.Context, websiteID uuid.UUID, urlPath string) (expdomain.HeatmapSnapshotInfo, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return expdomain.HeatmapSnapshotInfo{}, err
	}
	var snap expdomain.HeatmapSnapshotInfo
	err = tx.QueryRow(ctx, `
		SELECT id, url_path, page_w, page_h, viewport_w, viewport_h, object_key, byte_length, captured_at
		FROM ingest_heatmap_snapshots
		WHERE website_id = $1 AND url_path = $2
	`, websiteID, urlPath).Scan(
		&snap.ID, &snap.URLPath, &snap.PageW, &snap.PageH,
		&snap.ViewportW, &snap.ViewportH, &snap.ObjectKey, &snap.ByteLength, &snap.CapturedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return expdomain.HeatmapSnapshotInfo{}, expdomain.ErrSnapshotNotFound
		}
		return expdomain.HeatmapSnapshotInfo{}, fmt.Errorf("find heatmap snapshot: %w", err)
	}
	return snap, nil
}
