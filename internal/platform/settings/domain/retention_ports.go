package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RetentionMissingDailyRow 表示待回填访次统计的历史日汇总行坐标。
type RetentionMissingDailyRow struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
	LocalDay       time.Time
}

// RetentionRollupPreview 表示汇总层 Dry-Run 预估待清理与保留行数。
type RetentionRollupPreview struct {
	DimRowsToDelete    int64
	VisitRowsToDelete  int64
	HourlyRowsToDelete int64
	DailyRowsToFold    int64
	DailyRowsPreserved int64
	ArchiveSitesCount  int64
}

// EventRetentionPort 为 platform.settings 向 ingest.event 声明的数据保留清理与回填统计窄口（通则 §1.8）。
type EventRetentionPort interface {
	GetMinUnprocessedWatermarkCreatedAt(ctx context.Context) (*time.Time, error)
	PurgeExpiredWebsiteEventsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredWatermarksAndSessionSeq(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (int64, int64, error)
	PreviewExpiredEvents(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (eventsCount, sessionSeqCount int64, err error)
	ComputeDailyVisitStatsForWindow(ctx context.Context, websiteID uuid.UUID, startUTC, endUTC time.Time) (visits, bounces, durationSec int64, err error)
}

// RollupRetentionPort 为 platform.settings 向 analytics.rollup 声明的分层清理、永久折叠与完整覆盖水位窄口。
type RollupRetentionPort interface {
	FirstPendingDailyEvent(ctx context.Context) (*time.Time, error)
	BackfillDailyStep(ctx context.Context, now time.Time) (progress, written bool, err error)
	PurgeExpiredDimHourlyBatch(ctx context.Context, dimCutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredVisitSummaryBatch(ctx context.Context, detailCutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredUTCHourly(ctx context.Context, hourlyCutoff time.Time) (int64, error)
	ListWebsitesWithExpiredSiteTZDaily(ctx context.Context, safeSummaryLocalDay time.Time) ([]uuid.UUID, error)
	FoldExpiredSiteTZDailyForSite(ctx context.Context, websiteID uuid.UUID, safeSummaryLocalDay time.Time, now time.Time) (int64, error)
	PreviewRollupRetention(ctx context.Context, dimCutoff, detailCutoff time.Time, hourlyCutoff, safeSummaryLocalDay *time.Time) (RetentionRollupPreview, error)
	ListDailyRowsMissingVisitStats(ctx context.Context, maxLocalDay time.Time, limit int32) ([]RetentionMissingDailyRow, error)
	GetEarliestPendingBackfillDay(ctx context.Context, maxLocalDay time.Time) (*time.Time, error)
	ApplyDailyVisitStatsBackfill(ctx context.Context, websiteID uuid.UUID, localDay time.Time, visits, bounces, durationSec int64, now time.Time) (int64, error)
	MarkDailyVisitStatsBackfilled(ctx context.Context, websiteID uuid.UUID, localDay time.Time, now time.Time) (int64, error)
	AdvanceDimCompleteSince(ctx context.Context, cutoffHour, now time.Time) error
	AdvanceHourlyCompleteSince(ctx context.Context, cutoffHour, now time.Time) error
}

// TelemetryRetentionPort 为 platform.settings 向 ingest.telemetry 声明的超期错误样本清理窄口。
type TelemetryRetentionPort interface {
	PurgeExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
	CountExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error)
}

// VitalsRetentionPort 为 platform.settings 向 ingest.vitals 声明的超期性能指标清理窄口。
type VitalsRetentionPort interface {
	PurgeExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error)
	CountExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error)
}

// AuthnRetentionPort 为 platform.settings 向 iam.authn 声明的过期会话、认证审计与 OIDC 临时记录清理窄口。
type AuthnRetentionPort interface {
	PurgeExpiredAuthRecords(ctx context.Context, sessionCutoff, auditCutoff, oidcCutoff time.Time, batchLimit int32) (sessionsDeleted, auditsDeleted int64, err error)
	CountExpiredAuthRecords(ctx context.Context, sessionCutoff, auditCutoff time.Time) (sessionsCount, auditsCount int64, err error)
}

// LinkHitRetentionPort 为 platform.settings 向 workspace.link 声明的超期短链/像素明细留痕清理窄口。
type LinkHitRetentionPort interface {
	PurgeExpiredLinkHitsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	CountExpiredLinkHits(ctx context.Context, cutoff time.Time) (int64, error)
}

// SecurityRetentionPort 为 platform.settings 向 iam.security 声明的超期 Step-Up 二次确认票据清理窄口。
type SecurityRetentionPort interface {
	PurgeExpiredStepUpTicketsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error)
	CountExpiredStepUpTickets(ctx context.Context, cutoff time.Time) (int64, error)
}
