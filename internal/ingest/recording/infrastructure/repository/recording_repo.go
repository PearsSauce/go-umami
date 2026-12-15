package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	recordingdomain "umami-go/internal/ingest/recording/domain"
	"umami-go/internal/ingest/recording/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// RecordingRepo 实现 ingest.recording 索引与热图坐标仓储，所有方法首行必须调用 inTx(ctx)（规范 §4.2）。
type RecordingRepo struct{}

func NewRecordingRepo() *RecordingRepo {
	return &RecordingRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *RecordingRepo) PersistReplayPackIndices(ctx context.Context, indices []recordingdomain.PackedChunkIndex) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	type sessAgg struct {
		websiteID  uuid.UUID
		sessionID  uuid.UUID
		entryURL   string
		startedAt  time.Time
		endedAt    time.Time
		chunkCount int32
		eventCount int32
		totalBytes int64
	}
	bySess := make(map[uuid.UUID]*sessAgg)
	now := time.Now().UTC()

	for _, idx := range indices {
		if err := q.InsertReplayChunk(ctx, db.InsertReplayChunkParams{
			ID:         idx.ID,
			WebsiteID:  idx.WebsiteID,
			SessionID:  idx.SessionID,
			ChunkIndex: idx.ChunkIndex,
			ObjectKey:  idx.ObjectKey,
			ByteOffset: idx.ByteOffset,
			ByteLength: idx.ByteLength,
			EventCount: idx.EventCount,
			Encoding:   idx.Encoding,
			StartedAt:  idx.StartedAt,
			EndedAt:    idx.EndedAt,
			CreatedAt:  idx.CreatedAt,
		}); err != nil {
			return fmt.Errorf("insert replay chunk: %w", err)
		}

		agg, ok := bySess[idx.SessionID]
		if !ok {
			agg = &sessAgg{
				websiteID: idx.WebsiteID,
				sessionID: idx.SessionID,
				entryURL:  idx.EntryURL,
				startedAt: idx.StartedAt,
				endedAt:   idx.EndedAt,
			}
			bySess[idx.SessionID] = agg
		}
		if idx.StartedAt.Before(agg.startedAt) {
			agg.startedAt = idx.StartedAt
		}
		if idx.EndedAt.After(agg.endedAt) {
			agg.endedAt = idx.EndedAt
		}
		agg.chunkCount++
		agg.eventCount += idx.EventCount
		agg.totalBytes += idx.ByteLength
	}

	for _, agg := range bySess {
		durMs := agg.endedAt.Sub(agg.startedAt).Milliseconds()
		if durMs < 0 {
			durMs = 0
		}
		if err := q.UpsertReplaySession(ctx, db.UpsertReplaySessionParams{
			WebsiteID:  agg.websiteID,
			SessionID:  agg.sessionID,
			EntryUrl:   agg.entryURL,
			StartedAt:  agg.startedAt,
			EndedAt:    agg.endedAt,
			DurationMs: durMs,
			ChunkCount: agg.chunkCount,
			EventCount: agg.eventCount,
			TotalBytes: agg.totalBytes,
			UpdatedAt:  now,
		}); err != nil {
			return fmt.Errorf("upsert replay session: %w", err)
		}
	}
	return nil
}

func (r *RecordingRepo) InsertHeatmapClicks(ctx context.Context, clicks []recordingdomain.HeatmapClick) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	for _, c := range clicks {
		if err := q.InsertHeatmapClick(ctx, db.InsertHeatmapClickParams{
			ID:        c.ID,
			WebsiteID: c.WebsiteID,
			UrlPath:   c.URLPath,
			Rx:        c.RX,
			Ry:        c.RY,
			PageW:     c.PageW,
			PageH:     c.PageH,
			ViewportW: c.ViewportW,
			ViewportH: c.ViewportH,
			Selector:  c.Selector,
			ElRelX:    c.ElRelX,
			ElRelY:    c.ElRelY,
			CreatedAt: c.CreatedAt,
		}); err != nil {
			return fmt.Errorf("insert heatmap click: %w", err)
		}
	}
	return nil
}

func (r *RecordingRepo) UpsertHeatmapSnapshot(ctx context.Context, snap recordingdomain.PersistedSnapshotMeta) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpsertHeatmapSnapshot(ctx, db.UpsertHeatmapSnapshotParams{
		ID:         snap.ID,
		WebsiteID:  snap.WebsiteID,
		UrlPath:    snap.URLPath,
		PageW:      snap.PageW,
		PageH:      snap.PageH,
		ViewportW:  snap.ViewportW,
		ViewportH:  snap.ViewportH,
		ObjectKey:  snap.ObjectKey,
		ByteLength: snap.ByteLength,
		CapturedAt: snap.CapturedAt,
	}); err != nil {
		return fmt.Errorf("upsert heatmap snapshot: %w", err)
	}
	return nil
}

// PurgeWebsiteRecordings 在事务内清空指定站点的录屏分片/会话及热图索引，并返回待事务外清理的孤儿对象键。
func (r *RecordingRepo) PurgeWebsiteRecordings(ctx context.Context, websiteID uuid.UUID) (int64, []string, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, nil, err
	}
	replayKeys, err := q.DeleteReplayChunksBySiteReturningKeys(ctx, websiteID)
	if err != nil {
		return 0, nil, fmt.Errorf("delete replay chunks by site: %w", err)
	}
	sessRows, err := q.DeleteReplaySessionsBySite(ctx, websiteID)
	if err != nil {
		return 0, nil, fmt.Errorf("delete replay sessions by site: %w", err)
	}
	clickRows, err := q.DeleteHeatmapClicksBySite(ctx, websiteID)
	if err != nil {
		return 0, nil, fmt.Errorf("delete heatmap clicks by site: %w", err)
	}
	snapKeys, err := q.DeleteHeatmapSnapshotsBySiteReturningKeys(ctx, websiteID)
	if err != nil {
		return 0, nil, fmt.Errorf("delete heatmap snapshots by site: %w", err)
	}

	orphans, err := resolveOrphanBlobKeys(ctx, q, replayKeys, snapKeys)
	if err != nil {
		return 0, nil, err
	}
	total := int64(len(replayKeys)) + sessRows + clickRows + int64(len(snapKeys))
	return total, orphans, nil
}

// PurgeExpiredRecordings 在事务内清理早于 cutoff 的录屏分片/会话与热图样本，并返回不再被任何索引引用的孤儿对象键。
func (r *RecordingRepo) PurgeExpiredRecordings(ctx context.Context, cutoff time.Time) (int64, []string, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, nil, err
	}
	utcCutoff := cutoff.UTC()
	replayKeys, err := q.DeleteExpiredReplayChunksReturningKeys(ctx, utcCutoff)
	if err != nil {
		return 0, nil, fmt.Errorf("delete expired replay chunks: %w", err)
	}
	sessRows, err := q.DeleteExpiredReplaySessions(ctx, utcCutoff)
	if err != nil {
		return 0, nil, fmt.Errorf("delete expired replay sessions: %w", err)
	}
	clickRows, err := q.DeleteExpiredHeatmapClicks(ctx, utcCutoff)
	if err != nil {
		return 0, nil, fmt.Errorf("delete expired heatmap clicks: %w", err)
	}
	snapKeys, err := q.DeleteExpiredHeatmapSnapshotsReturningKeys(ctx, utcCutoff)
	if err != nil {
		return 0, nil, fmt.Errorf("delete expired heatmap snapshots: %w", err)
	}

	orphans, err := resolveOrphanBlobKeys(ctx, q, replayKeys, snapKeys)
	if err != nil {
		return 0, nil, err
	}
	total := int64(len(replayKeys)) + sessRows + clickRows + int64(len(snapKeys))
	return total, orphans, nil
}

func resolveOrphanBlobKeys(ctx context.Context, q *db.Queries, replayKeys, snapKeys []string) ([]string, error) {
	uniqueReplay := deduplicateKeys(replayKeys)
	stillReferenced := make(map[string]struct{})
	if len(uniqueReplay) > 0 {
		alive, err := q.ListStillReferencedReplayObjectKeys(ctx, uniqueReplay)
		if err != nil {
			return nil, fmt.Errorf("list still referenced replay keys: %w", err)
		}
		for _, k := range alive {
			stillReferenced[k] = struct{}{}
		}
	}

	out := make([]string, 0, len(uniqueReplay)+len(snapKeys))
	seen := make(map[string]struct{}, len(uniqueReplay)+len(snapKeys))
	for _, k := range uniqueReplay {
		if _, alive := stillReferenced[k]; alive {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	for _, k := range snapKeys {
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out, nil
}

func deduplicateKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}
