package domain

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrWebsiteForbidden  = errors.New("overview: website access forbidden")
	ErrWebsiteNotFound   = errors.New("overview: website not found")
	ErrUnsupportedFilter = errors.New("overview: unsupported or unsafe filter")
)

// FilterOp 定义受控动态筛选允许的比较算子白名单。
type FilterOp string

const (
	OpEq    FilterOp = "eq"
	OpNeq   FilterOp = "neq"
	OpRegex FilterOp = "regex"
)

// FilterClause 表示一条经前端查询参数解析的维度筛选条件。
type FilterClause struct {
	Column string
	Op     FilterOp
	Value  string
}

// WebsiteScope 表示经多租户鉴权核验后的不可变站点上下文（规范 §9.2）。
type WebsiteScope struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
}

// WebsiteAccessReader 为 analytics.overview 向 workspace.website 声明的消费方窄口（通则 §1.8）。
type WebsiteAccessReader interface {
	AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (WebsiteScope, error)
}

// ShareScope 表示经公开 share_id 解析出的只读站点视图（不含 user_id/team_id 等私密归属字段）。
type ShareScope struct {
	WebsiteID      uuid.UUID `json:"-"`
	Name           string    `json:"name"`
	Domain         string    `json:"domain"`
	ReportTimezone string    `json:"report_timezone"`
	ShareID        string    `json:"share_id"`
}

// ShareSiteAccessReader 为公开分享只读接口向 workspace.website 声明的窄口。
type ShareSiteAccessReader interface {
	ResolveByShareID(ctx context.Context, shareID string) (ShareScope, error)
}

// SiteLifetimeTotals 表示站点的开站至今永久累计总指标（融合永久归档基线 + 全部按日精确位图，永不因明细清理而丢失）。
type SiteLifetimeTotals struct {
	WebsiteID            uuid.UUID  `json:"website_id"`
	Timezone             string     `json:"timezone"`
	FirstDay             string     `json:"first_day,omitempty"`
	ArchivedBefore       string     `json:"archived_before,omitempty"`
	DetailAvailableSince *time.Time `json:"detail_available_since,omitempty"`
	HasArchivedHistory   bool       `json:"has_archived_history"`
	HistoryGap           bool       `json:"history_gap,omitempty"`
	Pageviews            int64      `json:"pageviews"`
	Events               int64      `json:"events"`
	Visitors             uint64     `json:"visitors"`
	Visits               int64      `json:"visits"`
	Bounces              int64      `json:"bounces"`
	TotalDurationSec     int64      `json:"total_duration_sec"`
}

// SiteDataBounds 描述站点各数据层的最早时间水位与显式完整覆盖边界，供覆盖范围判定与归档保护路由使用。
type SiteDataBounds struct {
	ArchiveFirstDay        *time.Time
	ArchivedBeforeDay      *time.Time
	EarliestDailyDay       *time.Time
	EarliestEventAt        *time.Time
	EarliestHourlyAt       *time.Time
	DetailCompleteSince    *time.Time
	DailyBackfillPending   bool
	HistoryGap             bool
	DimCompleteSince       *time.Time
	DimEventsCompleteSince *time.Time
	HourlyCompleteSince    *time.Time
}

// SiteDataCoverage 描述当前查询窗相对于明细保留水位的覆盖状态。
type SiteDataCoverage struct {
	DetailCoverage       string     `json:"detail_coverage"`
	SummarySince         string     `json:"summary_since,omitempty"`
	DetailAvailableSince *time.Time `json:"detail_available_since,omitempty"`
	ArchivedBefore       string     `json:"archived_before,omitempty"`
	HasArchivedHistory   bool       `json:"has_archived_history"`
	HistoryGap           bool       `json:"history_gap,omitempty"`
}

// EvaluateDataCoverage 纯计算当前查询区间相对于明细与汇总水位的覆盖状态（零 DB 可独立单测）。
func EvaluateDataCoverage(bounds SiteDataBounds, siteTZ string, start, end time.Time, allTime bool) SiteDataCoverage {
	loc, err := time.LoadLocation(siteTZ)
	if err != nil {
		loc = time.UTC
	}

	var earliestSummaryDay *time.Time
	if bounds.ArchiveFirstDay != nil {
		d := normalizeDayDate(*bounds.ArchiveFirstDay)
		earliestSummaryDay = &d
	}
	if bounds.EarliestDailyDay != nil {
		d := normalizeDayDate(*bounds.EarliestDailyDay)
		if earliestSummaryDay == nil || d.Before(*earliestSummaryDay) {
			earliestSummaryDay = &d
		}
	}
	var earliestEventDay *time.Time
	if bounds.EarliestEventAt != nil {
		lt := bounds.EarliestEventAt.In(loc)
		d := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, time.UTC)
		earliestEventDay = &d
		if earliestSummaryDay == nil || d.Before(*earliestSummaryDay) {
			earliestSummaryDay = &d
		}
	}

	out := SiteDataCoverage{
		DetailCoverage: "full",
	}
	if earliestSummaryDay != nil {
		out.SummarySince = earliestSummaryDay.Format("2006-01-02")
	}
	if bounds.ArchivedBeforeDay != nil {
		out.ArchivedBefore = normalizeDayDate(*bounds.ArchivedBeforeDay).Format("2006-01-02")
	}

	// 新站点以实际提交的明细清理边界为准，首条剩余事件之前的无流量时段仍然完整。
	// 旧站点仅在存在更早汇总或明确的历史缺口时才根据明细推断，小时桶须与事件所属整点比较。
	olderHour := bounds.EarliestHourlyAt != nil && (bounds.EarliestEventAt == nil ||
		bounds.EarliestHourlyAt.Before(bounds.EarliestEventAt.UTC().Truncate(time.Hour)))
	// 回填任务首次运行前，还没有持久化缺口标记。已存在的更早小时行能证实部分历史无法恢复。
	historyGap := bounds.HistoryGap || (bounds.DailyBackfillPending && olderHour)
	out.HasArchivedHistory = bounds.DetailCompleteSince != nil || bounds.HistoryGap ||
		bounds.ArchivedBeforeDay != nil || olderHour ||
		(earliestSummaryDay != nil && (earliestEventDay == nil || earliestSummaryDay.Before(*earliestEventDay)))
	if !out.HasArchivedHistory {
		return out
	}

	boundary := bounds.DetailCompleteSince
	if boundary == nil {
		boundary = bounds.EarliestEventAt
	}
	if boundary == nil {
		out.DetailCoverage = "summary_only"
		out.HistoryGap = historyGap
		return out
	}

	detailStart := boundary.UTC()
	out.DetailAvailableSince = &detailStart
	if allTime || start.Before(detailStart) {
		out.HistoryGap = historyGap
		// 同一时刻的事件可能分批清理，完整边界之前仍有明细时不能标为仅汇总。
		if bounds.EarliestEventAt == nil || (!allTime && !end.After(detailStart) && !bounds.EarliestEventAt.Before(end)) {
			out.DetailCoverage = "summary_only"
		} else {
			out.DetailCoverage = "partial"
		}
	}
	return out
}

func normalizeDayDate(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// SharedOverviewResult 仅向公开分享访客暴露汇总、按日时序、永久累计总计、实时活跃、Top 页面与地理聚合排行，不暴露个体明细。
type SharedOverviewResult struct {
	Website        ShareScope          `json:"website"`
	Stats          OverviewStats       `json:"stats"`
	Lifetime       *SiteLifetimeTotals `json:"lifetime,omitempty"`
	Granularity    string              `json:"granularity,omitempty"`
	DetailVisitors uint64              `json:"detail_visitors,omitempty"`
	Series         []TimeSeriesPoint   `json:"series"`
	Active         uint64              `json:"active_visitors"`
	TopPages       []MetricItem        `json:"top_pages"`
	Countries      []MetricItem        `json:"countries"`
	Regions        []MetricItem        `json:"regions"`
	Cities         []MetricItem        `json:"cities"`
}

// SharedTotalsResult 为轻量公开总计接口响应（供博客页脚等挂件跨域只读获取开站总 PV/UV 与在线数）。
type SharedTotalsResult struct {
	Website  ShareScope         `json:"website"`
	Lifetime SiteLifetimeTotals `json:"lifetime"`
	Active   uint64             `json:"active_visitors"`
}

// OverviewStats 为大盘概览聚合结果（含 100% 精确 UV、精确会话统计、实际命中路由层与归档覆盖元数据）。
type OverviewStats struct {
	WebsiteID            uuid.UUID  `json:"website_id"`
	Timezone             string     `json:"timezone"`
	RouteUsed            QueryRoute `json:"route_used"`
	Pageviews            int64      `json:"pageviews"`
	Events               int64      `json:"events"`
	Visitors             uint64     `json:"visitors"`
	Visits               int64      `json:"visits"`
	Bounces              int64      `json:"bounces"`
	TotalDurationSec     int64      `json:"total_duration_sec"`
	DetailCoverage       string     `json:"detail_coverage,omitempty"`
	SummarySince         string     `json:"summary_since,omitempty"`
	DetailAvailableSince *time.Time `json:"detail_available_since,omitempty"`
	ArchivedBefore       string     `json:"archived_before,omitempty"`
	TimezoneFallback     bool       `json:"timezone_fallback,omitempty"`
	HistoryGap           bool       `json:"history_gap,omitempty"`
}

// VisitSummaryStats 表示查询窗与筛选条件下的精确访问次数、跳出次数与总停留秒数。
type VisitSummaryStats struct {
	Visits           int64
	Bounces          int64
	TotalDurationSec int64
}

// TimeSeriesPoint 表示按目标时区自然日切分的单日 PV 与 100% 精确 UV。
type TimeSeriesPoint struct {
	Date      string `json:"date"`
	Pageviews int64  `json:"pageviews"`
	Visitors  uint64 `json:"visitors"`
}

// ActiveVisitors 表示近 30 分钟实时活跃精确访客数。
type ActiveVisitors struct {
	WebsiteID     uuid.UUID `json:"website_id"`
	Visitors      uint64    `json:"visitors"`
	WindowMinutes int       `json:"window_minutes"`
}

// MetricItem 表示单一维度排行项（含精确 UV、PV，以及地理维度的国家/省州归属与城市中心坐标）。
type MetricItem struct {
	Value     string   `json:"value"`
	Pageviews int64    `json:"pageviews"`
	Visitors  uint64   `json:"visitors"`
	Country   string   `json:"country,omitempty"`
	Region    string   `json:"region,omitempty"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// SessionSummaryItem 表示单次访问会话摘要明细（含地理与客户端环境信息）。
type SessionSummaryItem struct {
	VisitID        uuid.UUID `json:"visit_id"`
	SessionSeq     int32     `json:"session_seq"`
	StartedAt      time.Time `json:"started_at"`
	EndedAt        time.Time `json:"ended_at"`
	Pageviews      int32     `json:"pageviews"`
	Events         int32     `json:"events"`
	EntryPath      string    `json:"entry_path"`
	ExitPath       string    `json:"exit_path"`
	Browser        string    `json:"browser"`
	OS             string    `json:"os"`
	Device         string    `json:"device"`
	Country        string    `json:"country"`
	Region         string    `json:"region"`
	City           string    `json:"city"`
	ReferrerDomain string    `json:"referrer_domain"`
}

// EventDetailItem 表示单条规范事件明细（含 IP 归属地脱敏聚合后的国家/省州/城市字段与自定义属性载荷，不含原始 IP）。
type EventDetailItem struct {
	EventID        uuid.UUID       `json:"event_id"`
	VisitID        uuid.UUID       `json:"visit_id"`
	SessionSeq     int32           `json:"session_seq"`
	EventType      int16           `json:"event_type"`
	URLPath        string          `json:"url_path"`
	ReferrerDomain string          `json:"referrer_domain"`
	Browser        string          `json:"browser"`
	OS             string          `json:"os"`
	Device         string          `json:"device"`
	Country        string          `json:"country"`
	Region         string          `json:"region"`
	City           string          `json:"city"`
	UTMSource      string          `json:"utm_source"`
	EventName      string          `json:"event_name"`
	Props          json.RawMessage `json:"props,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

// DetailsFilter 定义会话与事件分页明细查询的附加受控筛选条件。
type DetailsFilter struct {
	Filters   []FilterClause
	Search    string
	EventType int16
	VisitID   *uuid.UUID
}

// SessionPage 表示带总数的会话分页查询结果。
type SessionPage struct {
	Total int64                `json:"total"`
	Items []SessionSummaryItem `json:"items"`
}

// EventPage 表示带总数的事件分页查询结果。
type EventPage struct {
	Total int64             `json:"total"`
	Items []EventDetailItem `json:"items"`
}

// EventDataFilter 定义自定义事件 JSONB 属性聚合的受控查询参数。
type EventDataFilter struct {
	Filters     []FilterClause
	EventName   string
	PropertyKey string
	Limit       int32
}

// EventDataPropertySummary 表示单个自定义事件属性键的覆盖统计摘要。
type EventDataPropertySummary struct {
	EventName    string `json:"event_name"`
	PropertyKey  string `json:"property_key"`
	Total        int64  `json:"total"`
	UniqueValues int64  `json:"unique_values"`
	Visitors     uint64 `json:"visitors"`
}

// EventDataRow 表示 (event_name, property_key, property_value) 的值分布聚合行。
type EventDataRow struct {
	EventName     string `json:"event_name"`
	PropertyKey   string `json:"property_key"`
	PropertyValue string `json:"property_value"`
	Total         int64  `json:"total"`
	Visitors      uint64 `json:"visitors"`
}

// EventDataResult 承载自定义事件属性键摘要与值分布明细，支持下钻筛选与导出。
type EventDataResult struct {
	WebsiteID   uuid.UUID                  `json:"website_id"`
	TotalEvents int64                      `json:"total_events"`
	Properties  []EventDataPropertySummary `json:"properties"`
	Items       []EventDataRow             `json:"items"`
}

// VisibleWebsiteSummary 为可选 Umami 生态只读兼容层提供的精简站点视图。
type VisibleWebsiteSummary struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Domain         string     `json:"domain"`
	ShareID        string     `json:"shareId,omitempty"`
	ReportTimezone string     `json:"reportTimezone"`
	ResetAt        *time.Time `json:"resetAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

// VisibleWebsitesReader 为可选 Umami 只读兼容层向 workspace.website 声明的站点列表窄口（通则 §1.8）。
type VisibleWebsitesReader interface {
	ListVisibleWebsites(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]VisibleWebsiteSummary, error)
}

// OverviewResult 同时承载单窗大盘聚合与按日/按月时序，避免同一查询重复解码位图。
type OverviewResult struct {
	Stats       OverviewStats     `json:"stats"`
	Granularity string            `json:"granularity,omitempty"`
	Series      []TimeSeriesPoint `json:"series"`
}

// Repository 定义 analytics.overview 只读分析仓储契约；实现首行必须走 inTx(ctx)。
type Repository interface {
	QuerySiteDataBounds(ctx context.Context, websiteID uuid.UUID) (SiteDataBounds, error)
	HasDimHourlyOverflow(ctx context.Context, websiteID uuid.UUID, dimType int16, start, end time.Time) (bool, error)
	QuerySiteLifetime(ctx context.Context, websiteID uuid.UUID, siteTZ string, includeSeries bool) (OverviewResult, SiteLifetimeTotals, error)
	QuerySiteTZBitmap(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (OverviewResult, error)
	QueryUTCHourlySplice(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time, singleDim *FilterClause) (OverviewResult, error)
	QueryHypercoreExact(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time, filters []FilterClause) (OverviewResult, error)
	QueryVisitSummaryStats(ctx context.Context, websiteID uuid.UUID, start, end time.Time, filters []FilterClause) (VisitSummaryStats, error)
	QueryActiveVisitors(ctx context.Context, websiteID uuid.UUID, since, now time.Time) (uint64, error)
	QueryMetrics(ctx context.Context, websiteID uuid.UUID, dimension string, start, end time.Time, filters []FilterClause, limit int32) ([]MetricItem, error)
	QuerySessions(ctx context.Context, websiteID uuid.UUID, start, end time.Time, filter DetailsFilter, limit, offset int32) (SessionPage, error)
	QueryEvents(ctx context.Context, websiteID uuid.UUID, start, end time.Time, filter DetailsFilter, limit, offset int32) (EventPage, error)
	QueryEventData(ctx context.Context, websiteID uuid.UUID, start, end time.Time, filter EventDataFilter) (EventDataResult, error)
}
