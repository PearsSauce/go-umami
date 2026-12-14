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
	InsertLinkHit(ctx context.Context, hit LinkHit) error
	ListLinkHits(ctx context.Context, websiteID, linkID uuid.UUID, limit int32) ([]LinkHit, error)
}
