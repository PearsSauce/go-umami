package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 ingest.telemetry 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	RecordErrorBatch(ctx context.Context, records []ErrorRecord) (int64, error)
	UpdateErrorIssueStatus(ctx context.Context, websiteID, issueID uuid.UUID, status string) (ErrorIssue, error)
}

// TelemetryPurger 定义按站点重置、按保留期清理与预估泳道 3 错误数据的事务内仓储窄口。
type TelemetryPurger interface {
	PurgeWebsiteTelemetry(ctx context.Context, websiteID uuid.UUID) (int64, error)
	PurgeExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
	CountExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
}
