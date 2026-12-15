package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// PersistedSnapshotMeta 表示已落盘 BlobStore 的热图快照索引记录。
type PersistedSnapshotMeta struct {
	ID         uuid.UUID
	WebsiteID  uuid.UUID
	URLPath    string
	PageW      int32
	PageH      int32
	ViewportW  int32
	ViewportH  int32
	ObjectKey  string
	ByteLength int64
	CapturedAt time.Time
}

// Repository 定义 ingest.recording 索引与热图坐标仓储契约；实现首行必须走 inTx(ctx)。
type Repository interface {
	PersistReplayPackIndices(ctx context.Context, indices []PackedChunkIndex) error
	InsertHeatmapClicks(ctx context.Context, clicks []HeatmapClick) error
	UpsertHeatmapSnapshot(ctx context.Context, snap PersistedSnapshotMeta) error
}

// RecordingPurger 定义按站点重置与按保留期清理录屏/热图索引的事务内仓储窄口。
// 返回已脱离全部索引引用的孤儿对象键列表，由调用方在事务提交后经 BlobStore 异步清理。
type RecordingPurger interface {
	PurgeWebsiteRecordings(ctx context.Context, websiteID uuid.UUID) (deletedRows int64, orphanBlobKeys []string, err error)
	PurgeExpiredRecordings(ctx context.Context, cutoff time.Time) (deletedRows int64, orphanBlobKeys []string, err error)
}
