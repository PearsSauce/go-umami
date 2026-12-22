package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// WebsiteLookup 是 ingest.vitals 向 workspace.website 声明的站点存在性窄口（通则 §1.8）。
type WebsiteLookup interface {
	ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error)
}

// WebsiteLifecycleReader 在批刷事务提交前锁定活动站点，返回各站点最近重置时间。
type WebsiteLifecycleReader interface {
	LockActiveWebsiteResets(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]time.Time, error)
}

// VitalsRateLimiter 抽象泳道 1 扩展 Core Web Vitals 的单站点防洪限流能力（内存或共享 Redis 令牌桶）。
type VitalsRateLimiter interface {
	Allow(websiteID uuid.UUID, cost int, now time.Time) (allowed bool, retryAfterSec int)
}
