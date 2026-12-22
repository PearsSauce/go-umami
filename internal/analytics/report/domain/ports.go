package domain

import (
	"context"
	"errors"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
)

var (
	ErrWebsiteForbidden = errors.New("report: website access forbidden")
	ErrWebsiteNotFound  = errors.New("report: website not found")
	ErrInvalidTimezone  = errors.New("report: invalid timezone")
	ErrInvalidTimeRange = errors.New("report: invalid time range")
	ErrInvalidReportArg = errors.New("report: invalid report parameters")
)

// WebsiteScope 表示经多租户（个人或团队）鉴权核验后的不可变站点上下文。
type WebsiteScope struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
}

// WebsiteAccessReader 为 analytics.report 向 workspace.website 与 iam.team 声明的消费方窄口（通则 §1.8）。
type WebsiteAccessReader interface {
	AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (WebsiteScope, error)
}

// RetentionRoute 标识留存位图实际命中的精确加速层，三层数学误差均为 0。
type RetentionRoute string

const (
	RetentionRouteSiteTZBitmap    RetentionRoute = "site_tz_bitmap"
	RetentionRouteUTCHourlySplice RetentionRoute = "utc_hourly_splice"
	RetentionRouteHypercoreExact  RetentionRoute = "hypercore_exact"
)

// FunnelEvent 为漏斗评估所需的最小有序事件投影。
type FunnelEvent struct {
	SessionSeq int32
	CreatedAt  time.Time
	EventType  int16
	URLPath    string
	EventName  string
}

// AttributionEvent 为归因评估所需的最小有序触点与目标事件投影。
type AttributionEvent struct {
	SessionSeq     int32
	CreatedAt      time.Time
	EventType      int16
	URLPath        string
	EventName      string
	ReferrerDomain string
	UTMSource      string
}

// Repository 定义 analytics.report 只读分析仓储契约；实现首行必须走 inTx(ctx)。
type Repository interface {
	LoadFunnelEvents(ctx context.Context, websiteID uuid.UUID, start, end time.Time, paths, eventNames []string) ([]FunnelEvent, error)
	GetRetentionBounds(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (RetentionBounds, error)
	LoadPendingRetentionBitmaps(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time) (map[string]*roaring.Bitmap, error)
	LoadSiteTZDailyBitmaps(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (map[string]*roaring.Bitmap, error)
	LoadUTCHourlySplicedBitmaps(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time) (map[string]*roaring.Bitmap, error)
	LoadHypercoreDailyBitmaps(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time) (map[string]*roaring.Bitmap, error)
	LoadAttributionEvents(ctx context.Context, websiteID uuid.UUID, lookbackStart, end time.Time) ([]AttributionEvent, error)
	QueryGoalsSummary(ctx context.Context, websiteID uuid.UUID, start, end time.Time, paths, eventNames []string) (totalVisitors int64, rows []GoalCountRow, err error)
	LoadJourneyPageviews(ctx context.Context, websiteID uuid.UUID, start, end time.Time) ([]JourneyEvent, error)
}
