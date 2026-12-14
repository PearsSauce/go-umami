package domain

import (
	"context"

	"github.com/google/uuid"
)

// WebsitePermissionReader 是 workspace.board 向 workspace.website 与 iam.team 声明的多租户权限窄口（通则 §1.8）。
type WebsitePermissionReader interface {
	ResolveWebsiteAccess(ctx context.Context, principalID, websiteID uuid.UUID) (AccessLevel, error)
}
