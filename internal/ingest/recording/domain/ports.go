package domain

import (
	"context"

	"github.com/google/uuid"
)

// WebsiteLookup 为 ingest.recording 向 workspace.website 声明的只读站点有效性校验窄口。
type WebsiteLookup interface {
	ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error)
}
