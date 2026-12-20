package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// UpsertIssueInput 描述聚合落库单条错误问题所需的批汇总参数。
type UpsertIssueInput struct {
	ID              uuid.UUID
	WebsiteID       uuid.UUID
	Fingerprint     string
	Name            string
	Message         string
	NormalizedStack string
	Occurrences     int64
	FirstSeenAt     time.Time
	LastSeenAt      time.Time
	LastURLPath     string
	LastRelease     string
}

// ErrorEventBatchItem 表示绑定所属 issue_id 后的待批插错误样本。
type ErrorEventBatchItem struct {
	IssueID uuid.UUID
	Record  ErrorRecord
}

// Repository 定义 ingest.telemetry 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	UpsertErrorIssue(ctx context.Context, in UpsertIssueInput) (ErrorIssue, error)
	InsertErrorEvent(ctx context.Context, issueID uuid.UUID, rec ErrorRecord) error
	CopyErrorEvents(ctx context.Context, items []ErrorEventBatchItem) (int64, error)
	UpdateErrorIssueStatus(ctx context.Context, websiteID, issueID uuid.UUID, status string) (ErrorIssue, error)
}

// TelemetryPurger 定义按站点重置、按保留期清理与预估泳道 3 错误数据的事务内仓储窄口。
type TelemetryPurger interface {
	PurgeWebsiteTelemetry(ctx context.Context, websiteID uuid.UUID) (int64, error)
	PurgeExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
	CountExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
}
