package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 workspace.link 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	CreateLink(ctx context.Context, item Link) (Link, error)
	ListLinksByWebsite(ctx context.Context, websiteID uuid.UUID, kind string) ([]Link, error)
	FindLinkByID(ctx context.Context, websiteID, linkID uuid.UUID) (Link, error)
	FindActiveLinkBySlug(ctx context.Context, slug, kind string) (Link, error)
	UpdateLink(ctx context.Context, websiteID, linkID uuid.UUID, name, targetURL string, enabled bool, updatedAt time.Time) (Link, error)
	DeleteLink(ctx context.Context, websiteID, linkID uuid.UUID) (int64, error)
	IncrementLinkHitCount(ctx context.Context, linkID uuid.UUID) error
	IncrementLinkHitCountBy(ctx context.Context, linkID uuid.UUID, delta int64) error
	ListExistingLinkIDs(ctx context.Context, linkIDs []uuid.UUID) ([]uuid.UUID, error)
	InsertLinkHit(ctx context.Context, hit LinkHit) error
	CopyLinkHits(ctx context.Context, hits []LinkHit) (int64, error)
	ListLinkHits(ctx context.Context, websiteID, linkID uuid.UUID, limit int32) ([]LinkHit, error)
}

// LinkHitPurger 定义保留期 GC 按批次清理过期短链与追踪像素明细留痕的事务内仓储契约（不影响累计 hit_count）。
type LinkHitPurger interface {
	PurgeExpiredLinkHitsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	CountExpiredLinkHits(ctx context.Context, cutoff time.Time) (int64, error)
}
