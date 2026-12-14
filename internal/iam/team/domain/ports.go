package domain

import (
	"context"

	"github.com/google/uuid"
)

// UserSummary 为 iam.team 向 iam.user 读取成员展示名的脱敏值对象。
type UserSummary struct {
	ID       uuid.UUID
	Username string
	Disabled bool
}

// UserDirectoryReader 是 iam.team 向 iam.user 声明的消费方窄口（通则 §1.8）。
type UserDirectoryReader interface {
	FindByUsername(ctx context.Context, username string) (UserSummary, error)
	FindByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]UserSummary, error)
}
