package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// UserSummary 为 iam.team 向 iam.user 读取成员展示名与管理面邮箱的脱敏值对象。
type UserSummary struct {
	ID          uuid.UUID
	Username    string
	DisplayName string
	Email       string
	Disabled    bool
}

// UserDirectoryReader 是 iam.team 向 iam.user 声明的消费方窄口（通则 §1.8）。
type UserDirectoryReader interface {
	FindByUsername(ctx context.Context, username string) (UserSummary, error)
	FindByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]UserSummary, error)
}

// TeamWebsitePort 是 iam.team 向 workspace.website 声明的团队托管站点只读与解散解绑窄口（通则 §1.8）。
type TeamWebsitePort interface {
	CountByTeamIDs(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]int64, error)
	ListByTeam(ctx context.Context, teamID uuid.UUID) ([]TeamWebsiteItem, error)
	DetachTeam(ctx context.Context, teamID uuid.UUID, updatedAt time.Time) (int64, error)
}
