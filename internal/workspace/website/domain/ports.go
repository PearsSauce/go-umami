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

// WebsiteDataPurger 是 workspace.website 声明的站点统计重置跨域窄口（通则 §1.8）。
// PurgeWebsiteDataTx 在调用方事务内清空所属统计与遥测表行并返回已失联的孤儿对象键；
// DeleteWebsiteBlobs 在事务提交后执行外部 BlobStore 物理删除，严禁在事务内执行外部 I/O（规范 §4.3）。
type WebsiteDataPurger interface {
	PurgeWebsiteDataTx(txCtx context.Context, websiteID uuid.UUID) (orphanBlobKeys []string, err error)
	DeleteWebsiteBlobs(ctx context.Context, objectKeys []string) error
}

// WebsiteCacheInvalidator 定义站点更新、删除、重置与分享开关提交后的事务外缓存失效窄口（规范 §4.4）。
type WebsiteCacheInvalidator interface {
	InvalidateWebsite(ctx context.Context, websiteID uuid.UUID, shareSlugs ...string)
}
