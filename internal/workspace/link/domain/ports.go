package domain

import (
	"context"

	"github.com/google/uuid"
)

// WebsitePermissionReader 是 workspace.link 向 workspace.website 与 iam.team 声明的多租户权限窄口（通则 §1.8）。
type WebsitePermissionReader interface {
	ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (AccessLevel, error)
}

// HitRecorder 抽象短链与追踪像素命中的非阻塞异步缓冲入口，避免公开跳转请求同步竞争主库行锁。
type HitRecorder interface {
	Enqueue(hit LinkHit) bool
}
