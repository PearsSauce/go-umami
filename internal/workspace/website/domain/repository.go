package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义站点聚合仓储契约，全部实现首行必须走 inTx(ctx) 事务守卫。
type Repository interface {
	Create(ctx context.Context, w Website) error
	FindByID(ctx context.Context, id uuid.UUID) (Website, error)
	FindByShareID(ctx context.Context, shareID string) (Website, error)
	Update(ctx context.Context, websiteID uuid.UUID, name, domain, reportTZ string, updatedAt time.Time) (Website, error)
	ResetTimestamp(ctx context.Context, websiteID uuid.UUID, resetAt time.Time) (Website, error)
	SoftDelete(ctx context.Context, websiteID uuid.UUID, deletedAt time.Time) error
	SetShareID(ctx context.Context, websiteID, userID uuid.UUID, shareID string, updatedAt time.Time) (Website, error)
	SetShareIDByID(ctx context.Context, websiteID uuid.UUID, shareID string, updatedAt time.Time) (Website, error)
	AssignTeam(ctx context.Context, websiteID uuid.UUID, teamID *uuid.UUID, updatedAt time.Time) (Website, error)
	ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]Website, error)
	ListVisible(ctx context.Context, userID uuid.UUID, teamIDs []uuid.UUID, limit, offset int32) ([]Website, error)
}
