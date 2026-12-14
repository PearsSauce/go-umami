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

// EventRepository 定义泳道 1 批刷落库仓储契约；实现首行必须走 inTx(ctx)。
type EventRepository interface {
	ResolveSessionSeqs(ctx context.Context, keys []SessionSeqKey, now time.Time) (map[SessionSeqKey]int32, error)
	CopyEvents(ctx context.Context, events []NormalizedEvent) (int64, error)
	RecordBatchWatermark(ctx context.Context, websiteID uuid.UUID, count int32, minAt, maxAt time.Time) error
}

// EventBuffer 定义本地环形 WAL（或后续 NATS JetStream）异步缓冲抽象。
type EventBuffer interface {
	Append(events ...NormalizedEvent) error
	DequeueBatch(max int) (events []NormalizedEvent, ack func() error, err error)
	PendingCount() int
	Close() error
}
