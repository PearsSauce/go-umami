package domain

import (
	"context"

	"github.com/google/uuid"
)

// TeamAccessLevel 表示用户在指定团队内对站点资产的权限等级。
type TeamAccessLevel uint8

const (
	TeamAccessNone TeamAccessLevel = iota
	TeamAccessRead
	TeamAccessWrite
)

// TeamPermissionReader 是 workspace.website 向 iam.team 声明的消费方窄口（通则 §1.8）。
type TeamPermissionReader interface {
	ListUserTeamIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	CheckTeamAccess(ctx context.Context, teamID, userID uuid.UUID) (TeamAccessLevel, error)
}
