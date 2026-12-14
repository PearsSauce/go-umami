package domain

import (
	"context"

	"github.com/google/uuid"
)

// WebsiteLookup 是 ingest.telemetry 向 workspace.website 声明的站点存在性窄口（通则 §1.8）。
type WebsiteLookup interface {
	ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error)
}
