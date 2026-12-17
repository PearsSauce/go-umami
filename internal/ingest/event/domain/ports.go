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

// GeoLocation 表示经客户端 IP 在内存中解析出的脱敏地理归属（仅含国家/省州/城市与城市级坐标，不含原始 IP）。
type GeoLocation struct {
	Country   string
	Region    string
	City      string
	Latitude  *float64
	Longitude *float64
}

// GeoLocator 定义采集入口事务外无阻塞 IP 归属地解析契约。
// 实现须内置内存缓存与超时降级，外部服务不可用时返回空值而不阻断采集。
type GeoLocator interface {
	Lookup(ctx context.Context, clientIP string) GeoLocation
}

// RateLimitSource 定义从运行期动态配置源读取单站点每分钟采集限流阈值的窄口（通则 §10.2）。
// 实现须在每次判定时实时求值，严禁在启动期缓存静态副本。
type RateLimitSource interface {
	MaxEventsPerMinute() int
}

// SiteRateLimiter 定义单站点采集内存令牌桶限流契约，防止单站点突刺写满全局本地环形 WAL。
type SiteRateLimiter interface {
	Allow(websiteID uuid.UUID, cost int, now time.Time) (allowed bool, retryAfterSec int)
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
	Region         string
	City           string
	Browser        string
	OS             string
	Device         string
	UTMSource      string
	EventName      string
	CreatedAt      time.Time
}

// WebsiteLifecycleState 描述批刷落库前所需的站点有效性与重置水位状态。
type WebsiteLifecycleState struct {
	Active  bool
	ResetAt *time.Time
}

// WebsiteLifecycleReader 为 ingest.event 批刷用例向 workspace.website 声明的生命周期窄口（通则 §1.8）。
type WebsiteLifecycleReader interface {
	ListLifecyclesByIDs(ctx context.Context, websiteIDs []uuid.UUID) (map[uuid.UUID]WebsiteLifecycleState, error)
}

// SiteBatchInsertStats 记录幂等落库后单个站点的真实净新增事件数与时间边界。
type SiteBatchInsertStats struct {
	InsertedCount int32
	MinCreatedAt  time.Time
	MaxCreatedAt  time.Time
}

// EventRepository 定义泳道 1 批刷落库与安全水位交接仓储契约；实现首行必须走 inTx(ctx)。
type EventRepository interface {
	ResolveSessionSeqs(ctx context.Context, keys []SessionSeqKey, now time.Time) (map[SessionSeqKey]int32, error)
	RecordBatchWatermark(ctx context.Context, websiteID uuid.UUID, count int32, minAt, maxAt time.Time) (int64, error)
	UpdateBatchWatermarkStats(ctx context.Context, batchID int64, count int32, minAt, maxAt time.Time) error
	DeleteBatchWatermarkByID(ctx context.Context, batchID int64) error
	CopyEvents(ctx context.Context, events []NormalizedEvent, batchIDs map[uuid.UUID]int64) (int64, map[uuid.UUID]SiteBatchInsertStats, error)
}

// WatermarkReader 定义供组合根适配器对接 analytics.rollup 的安全水位读取契约。
type WatermarkReader interface {
	ClaimSafeWatermarks(ctx context.Context, limit int32) ([]SafeWatermark, error)
	ListEventsByBatchIDs(ctx context.Context, websiteID uuid.UUID, batchIDs []int64) ([]RollupSourceEvent, error)
	MarkWatermarksProcessed(ctx context.Context, batchIDs []int64) error
}

// EventPurger 定义按站点重置、未汇总水位护栏、分批清理与回填统计的事务内仓储窄口。
type EventPurger interface {
	PurgeWebsiteEvents(ctx context.Context, websiteID uuid.UUID) (int64, error)
	GetMinUnprocessedWatermarkCreatedAt(ctx context.Context) (*time.Time, error)
	PurgeExpiredWebsiteEventsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredWatermarksAndSessionSeq(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (int64, int64, error)
	PreviewExpiredEvents(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (eventsCount, sessionSeqCount int64, err error)
	ComputeDailyVisitStatsForWindow(ctx context.Context, websiteID uuid.UUID, startUTC, endUTC time.Time) (visits, bounces, durationSec int64, err error)
}

// EventBuffer 定义本地环形 WAL（或后续 NATS JetStream）异步缓冲抽象。
type EventBuffer interface {
	Append(events ...NormalizedEvent) error
	DequeueBatch(max int) (events []NormalizedEvent, ack func() error, err error)
	PendingCount() int
	Close() error
}
