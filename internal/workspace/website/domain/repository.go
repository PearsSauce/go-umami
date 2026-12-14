package domain

import (
	"context"

	"github.com/google/uuid"
)

// Repository 定义站点聚合仓储契约，全部实现首行必须走 inTx(ctx) 事务守卫。
type Repository interface {
	Create(ctx context.Context, w Website) error
	FindByID(ctx context.Context, id uuid.UUID) (Website, error)
	ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]Website, error)
}
