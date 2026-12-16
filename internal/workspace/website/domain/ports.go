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
	// TeamAccessManage 对应 team-owner 与 team-manager，允许执行删除与重置统计等高危操作。
	TeamAccessManage
)

// OwnerSummary 为 workspace.website 向 iam.user 读取站点归属人的脱敏值对象。
type OwnerSummary struct {
	ID          uuid.UUID
	Username    string
	DisplayName string
	Email       string
	Role        string
	Disabled    bool
}

// TeamSummary 为 workspace.website 向 iam.team 读取归属团队名称的值对象。
type TeamSummary struct {
	ID   uuid.UUID
	Name string
}

// OwnershipDirectoryReader 是 workspace.website 读取归属用户与归属团队元数据的消费方窄口（通则 §1.8）。
type OwnershipDirectoryReader interface {
	FindUsersByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]OwnerSummary, error)
	FindUserByID(ctx context.Context, id uuid.UUID) (OwnerSummary, error)
	FindTeamsByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]TeamSummary, error)
	TeamExists(ctx context.Context, teamID uuid.UUID) (bool, error)
}

// TeamPermissionReader 是 workspace.website 向 iam.team 声明的消费方窄口（通则 §1.8）。
type TeamPermissionReader interface {
	ListUserTeamIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	CheckTeamAccess(ctx context.Context, teamID, userID uuid.UUID) (TeamAccessLevel, error)
}

// WebsiteDataPurger 是 workspace.website 声明的站点统计重置跨域窄口（通则 §1.8）。
// PurgeWebsiteDataTx 在调用方事务内清空所属统计与遥测表行。
type WebsiteDataPurger interface {
	PurgeWebsiteDataTx(txCtx context.Context, websiteID uuid.UUID) error
}

// WebsiteCacheInvalidator 定义站点更新、删除、重置与分享开关提交后的事务外缓存失效窄口（规范 §4.4）。
type WebsiteCacheInvalidator interface {
	InvalidateWebsite(ctx context.Context, websiteID uuid.UUID, shareSlugs ...string)
}
