package command

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	recordingdomain "umami-go/internal/ingest/recording/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/blobstore"
	"umami-go/shared/infrastructure/database"
)

// FlushRecording 严格遵循规范 §4.4：先在数据库事务外将按站 .pack 与快照写入 BlobStore，
// 再开启短事务落库 PG 索引；若索引事务失败则于事务外补偿删除孤儿对象。
type FlushRecording struct {
	txMgr database.TransactionManager
	repo  recordingdomain.Repository
	blobs blobstore.Store
}

func NewFlushRecording(
	txMgr database.TransactionManager,
	repo recordingdomain.Repository,
	blobs blobstore.Store,
) *FlushRecording {
	return &FlushRecording{txMgr: txMgr, repo: repo, blobs: blobs}
}

// HandleReplayBatch 按 website_id 分组独立打包并落盘，严禁多站混包（规范 §9.2）。
func (uc *FlushRecording) HandleReplayBatch(ctx context.Context, chunks []recordingdomain.ReplayEnvelope) (int, error) {
	if len(chunks) == 0 {
		return 0, nil
	}
	bySite := make(map[uuid.UUID][]recordingdomain.ReplayEnvelope)
	for _, ch := range chunks {
		bySite[ch.WebsiteID] = append(bySite[ch.WebsiteID], ch)
	}

	now := time.Now().UTC()
	persisted := 0
	for siteID, siteChunks := range bySite {
		objectKey := recordingdomain.ReplayPackObjectKey(siteID, now, idgen.MustNewV7())
		packBytes, indices, err := recordingdomain.PackWebsiteChunks(siteID, objectKey, siteChunks, now)
		if err != nil {
			return persisted, err
		}
		// 1. 事务外写 BlobStore。
		if _, err := uc.blobs.Put(ctx, objectKey, bytes.NewReader(packBytes)); err != nil {
			return persisted, fmt.Errorf("put replay pack blob: %w", err)
		}
		// 2. 短事务写 PG 索引表。
		if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			return uc.repo.PersistReplayPackIndices(txCtx, indices)
		}); err != nil {
			// 3. 事务失败后于事务外补偿清理孤儿对象。
			_ = uc.blobs.Delete(context.Background(), objectKey)
			return persisted, fmt.Errorf("persist replay pack index: %w", err)
		}
		persisted += len(siteChunks)
	}
	return persisted, nil
}

// HandleHeatmapClicks 将热图点击坐标批写入数据库。
func (uc *FlushRecording) HandleHeatmapClicks(ctx context.Context, clicks []recordingdomain.HeatmapClick) (int, error) {
	if len(clicks) == 0 {
		return 0, nil
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.repo.InsertHeatmapClicks(txCtx, clicks)
	}); err != nil {
		return 0, fmt.Errorf("persist heatmap clicks: %w", err)
	}
	return len(clicks), nil
}

// HandleHeatmapSnapshots 先在事务外写入压缩 HTML 快照至 BlobStore，再短事务更新快照索引。
func (uc *FlushRecording) HandleHeatmapSnapshots(ctx context.Context, snaps []recordingdomain.HeatmapSnapshotEnvelope) (int, error) {
	if len(snaps) == 0 {
		return 0, nil
	}
	persisted := 0
	for _, snap := range snaps {
		compressed, err := recordingdomain.CompressSnapshotHTML(snap.HTML)
		if err != nil {
			return persisted, err
		}
		snapID := idgen.MustNewV7()
		objectKey := recordingdomain.HeatmapSnapshotObjectKey(snap.WebsiteID, snap.CapturedAt, snapID)
		if _, err := uc.blobs.Put(ctx, objectKey, bytes.NewReader(compressed)); err != nil {
			return persisted, fmt.Errorf("put heatmap snapshot blob: %w", err)
		}
		meta := recordingdomain.PersistedSnapshotMeta{
			ID:         snapID,
			WebsiteID:  snap.WebsiteID,
			URLPath:    recordingdomain.NormalizeURLPath(snap.URLPath),
			PageW:      snap.PageW,
			PageH:      snap.PageH,
			ViewportW:  snap.ViewportW,
			ViewportH:  snap.ViewportH,
			ObjectKey:  objectKey,
			ByteLength: int64(len(compressed)),
			CapturedAt: snap.CapturedAt.UTC(),
		}
		if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			return uc.repo.UpsertHeatmapSnapshot(txCtx, meta)
		}); err != nil {
			_ = uc.blobs.Delete(context.Background(), objectKey)
			return persisted, fmt.Errorf("persist heatmap snapshot index: %w", err)
		}
		persisted++
	}
	return persisted, nil
}
