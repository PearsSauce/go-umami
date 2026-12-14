package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// WebsiteLookup 为 ingest.event 向 workspace.website 声明的跨域窄口（通则 §1.8）。
// 由 cmd/fx/adapters.go 绑定具体实现，采集入口严禁直接 import workspace/website/infrastructure。
type WebsiteLookup interface {
	ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error)
}

// SessionSeqKey 用于在批刷事务内对多站点、多盐周期会话做字典序去重排序，消除并发死锁。
type SessionSeqKey struct {
	SaltPeriod time.Time
	WebsiteID  uuid.UUID
	SessionID  uuid.UUID
}

// SafeWatermark 表示 commit_xid 严格小于 pg_snapshot_xmin 的已提交待汇总批次。
type SafeWatermark struct {
	BatchID      int64
	WebsiteID    uuid.UUID
	EventCount   int32
	MinCreatedAt time.Time
	MaxCreatedAt time.Time
}

// RollupSourceEvent 为供 analytics.rollup 消费的只读事件精简视图。
type RollupSourceEvent struct {
	EventID        uuid.UUID
	WebsiteID      uuid.UUID
	SessionSeq     int32
	VisitID        uuid.UUID
	EventType      int16
	URLPath        string
	ReferrerDomain string
	Country        string
	Browser        string
	OS             string
	Device         string
	UTMSource      string
	EventName      string
	CreatedAt      time.Time
}

// EventRepository 定义泳道 1 批刷落库与安全水位交接仓储契约；实现首行必须走 inTx(ctx)。
type EventRepository interface {
	ResolveSessionSeqs(ctx context.Context, keys []SessionSeqKey, now time.Time) (map[SessionSeqKey]int32, error)
	RecordBatchWatermark(ctx context.Context, websiteID uuid.UUID, count int32, minAt, maxAt time.Time) (int64, error)
	CopyEvents(ctx context.Context, events []NormalizedEvent, batchIDs map[uuid.UUID]int64) (int64, error)
}

// WatermarkReader 定义供组合根适配器对接 analytics.rollup 的安全水位读取契约。
type WatermarkReader interface {
	ClaimSafeWatermarks(ctx context.Context, limit int32) ([]SafeWatermark, error)
	ListEventsByBatchIDs(ctx context.Context, websiteID uuid.UUID, batchIDs []int64) ([]RollupSourceEvent, error)
	MarkWatermarksProcessed(ctx context.Context, batchIDs []int64) error
}

// EventBuffer 定义本地环形 WAL（或后续 NATS JetStream）异步缓冲抽象。
type EventBuffer interface {
	Append(events ...NormalizedEvent) error
	DequeueBatch(max int) (events []NormalizedEvent, ack func() error, err error)
	PendingCount() int
	Close() error
}
