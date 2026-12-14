package domain

import (
	"context"

	"github.com/google/uuid"
)

// AccessLevel 表示调用方在指定站点上的访问权限（兼顾个人归属与四级团队 RBAC）。
type AccessLevel uint8

const (
	AccessNone AccessLevel = iota
	AccessRead
	AccessWrite
)

// WebsitePermissionReader 是 workspace.segment 向 workspace.website 与 iam.team 声明的消费方窄口（通则 §1.8）。
type WebsitePermissionReader interface {
	CheckWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (AccessLevel, error)
}
