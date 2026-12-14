package domain

import (
	"context"

	"github.com/google/uuid"
)

// UserStatusReader 是 iam.apikey 向 iam.user 声明的窄口，实时校验归属用户未停用（通则 §1.8）。
type UserStatusReader interface {
	GetActiveUserRole(ctx context.Context, userID uuid.UUID) (role string, active bool, err error)
}
