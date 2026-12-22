package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// WebsiteLookup 是 ingest.telemetry 向 workspace.website 声明的站点存在性窄口（通则 §1.8）。
type WebsiteLookup interface {
	ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error)
}

// WebsiteLifecycleReader 在批刷事务提交前锁定活动站点，返回各站点最近重置时间。
type WebsiteLifecycleReader interface {
	LockActiveWebsiteResets(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]time.Time, error)
}

// ErrorRateLimiter 定义泳道 3 错误风暴限流契约（支持本地内存与共享 Redis 令牌桶）。
type ErrorRateLimiter interface {
	Allow(websiteID uuid.UUID, now time.Time) bool
}
