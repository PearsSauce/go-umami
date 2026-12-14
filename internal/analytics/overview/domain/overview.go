package domain

import (
	"context"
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

// OverviewStats 为大盘概览聚合结果（含 100% 精确 UV 与实际命中路由层）。
type OverviewStats struct {
	WebsiteID uuid.UUID  `json:"website_id"`
	Timezone  string     `json:"timezone"`
	RouteUsed QueryRoute `json:"route_used"`
	Pageviews int64      `json:"pageviews"`
	Events    int64      `json:"events"`
	Visitors  uint64     `json:"visitors"`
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

// OverviewResult 同时承载单窗大盘聚合与按日时序，避免同一查询重复解码位图。
type OverviewResult struct {
	Stats  OverviewStats     `json:"stats"`
	Series []TimeSeriesPoint `json:"series"`
}

// Repository 定义 analytics.overview 只读分析仓储契约；实现首行必须走 inTx(ctx)。
type Repository interface {
	QuerySiteTZBitmap(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (OverviewResult, error)
	QueryUTCHourlySplice(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time, singleDim *FilterClause) (OverviewResult, error)
	QueryHypercoreExact(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time, filters []FilterClause) (OverviewResult, error)
	QueryActiveVisitors(ctx context.Context, websiteID uuid.UUID, since, now time.Time) (uint64, error)
}
