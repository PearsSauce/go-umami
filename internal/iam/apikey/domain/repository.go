package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 iam.apikey 仓储契约；全部实现首行必须调用 inTx(ctx) 事务守卫。
type Repository interface {
	Create(ctx context.Context, key APIKey) error
	FindActiveByHash(ctx context.Context, keyHash string, now time.Time) (APIKey, error)
	ListByUser(ctx context.Context, userID uuid.UUID) ([]APIKey, error)
	Revoke(ctx context.Context, keyID, userID uuid.UUID, revokedAt time.Time) error
}
