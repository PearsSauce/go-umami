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

// Repository 定义 ingest.telemetry 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	UpsertErrorIssue(ctx context.Context, in UpsertIssueInput) (ErrorIssue, error)
	InsertErrorEvent(ctx context.Context, issueID uuid.UUID, rec ErrorRecord) error
	UpdateErrorIssueStatus(ctx context.Context, websiteID, issueID uuid.UUID, status string) (ErrorIssue, error)
}
