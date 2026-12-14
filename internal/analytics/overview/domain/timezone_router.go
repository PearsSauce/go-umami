package domain

import (
	"errors"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
)

// QueryRoute 标识全时区 100% 精确 UV 分层查询路由目标（总报告 §3.2、规范 §8.4）。
type QueryRoute string

const (
	// RouteSiteTZBitmap 命中站点主报表时区日/月位图（site_tz_uv_daily / site_tz_dim_uv_daily）。
	RouteSiteTZBitmap QueryRoute = "site_tz_bitmap"
	// RouteUTCHourlySplice 命中全量 UTC 小时位图或 90 天维度小时位图按整点边界拼接。
	RouteUTCHourlySplice QueryRoute = "utc_hourly_splice"
	// RouteHypercoreExact 强制回落 TimescaleDB Hypercore 压缩原表精确 AT TIME ZONE 计算。
	RouteHypercoreExact QueryRoute = "hypercore_exact"
)

var (
	ErrInvalidTimeRange = errors.New("overview: end time must be after start time")
	ErrInvalidTimezone  = errors.New("overview: invalid IANA timezone")
)

// ExactUVQuerySpec 描述一次精确 UV 查询的时区与筛选特征，用于领域层纯路由决策。
type ExactUVQuerySpec struct {
	SiteReportTimezone   string
	ViewerTimezone       string
	Start                time.Time
	End                  time.Time
	SessionDimCount      int
	EventEqualDimCount   int
	HasFuzzyOrRegex      bool
	HasJSONBOrCohort     bool
	HasExcludeBounce     bool
	HasFunnelOrJourney   bool
	URLCardinalityExceed bool
}

// RouteExactUVQuery 执行全时区 100% 精确 UV 路由决策（2026-12-14 定案，闭合 T1）。
// 严禁对 >=2 个事件维 AND、模糊/正则、JSONB/Cohort、非整点偏移时区或 >90 天跨时区筛选误用位图交集，
// 违约表现：跨日/半小时时区边界错位或双事件维位图交集导致 UV 假阳性虚增。
func RouteExactUVQuery(spec ExactUVQuerySpec) (QueryRoute, error) {
	if !spec.End.After(spec.Start) {
		return "", ErrInvalidTimeRange
	}
	viewerLoc, err := time.LoadLocation(spec.ViewerTimezone)
	if err != nil {
		return "", ErrInvalidTimezone
	}
	siteLoc, err := time.LoadLocation(spec.SiteReportTimezone)
	if err != nil {
		return "", ErrInvalidTimezone
	}

	// 集合论硬红线：以下任意特征无法通过单维位图交集等价表达，必须回落 Hypercore 精确原表。
	if spec.EventEqualDimCount >= 2 ||
		spec.HasFuzzyOrRegex ||
		spec.HasJSONBOrCohort ||
		spec.HasExcludeBounce ||
		spec.HasFunnelOrJourney ||
		spec.URLCardinalityExceed {
		return RouteHypercoreExact, nil
	}

	// 非整点偏移时区（如 Asia/Kolkata +05:30、Asia/Kathmandu +05:45）无法对齐 UTC 小时桶，强制回落原表。
	if !isWholeHourOffsetInWindow(viewerLoc, spec.Start, spec.End) {
		return RouteHypercoreExact, nil
	}

	// 查看者时区与站点主报表时区一致，且站点主时区本身为整点偏移时，命中主时区日/月精确位图。
	if spec.ViewerTimezone == spec.SiteReportTimezone && isWholeHourOffsetInWindow(siteLoc, spec.Start, spec.End) {
		return RouteSiteTZBitmap, nil
	}

	// 跨整点时区且携带维度筛选时，仅近 90 天命中 dim_uv_hourly，超过 90 天回落 Hypercore。
	hasFilter := spec.SessionDimCount > 0 || spec.EventEqualDimCount > 0
	if hasFilter && spec.End.Sub(spec.Start) > 90*24*time.Hour {
		return RouteHypercoreExact, nil
	}

	return RouteUTCHourlySplice, nil
}

// isWholeHourOffsetInWindow 抽样检查查询区间起点、终点及跨季中点的 UTC 偏移是否均为整小时（3600 秒整数倍）。
func isWholeHourOffsetInWindow(loc *time.Location, start, end time.Time) bool {
	checkpoints := []time.Time{
		start.In(loc),
		end.In(loc),
		start.Add(end.Sub(start) / 2).In(loc),
	}
	for _, ts := range checkpoints {
		_, offset := ts.Zone()
		if offset%3600 != 0 {
			return false
		}
	}
	return true
}

// RetentionCell 表示窗口精确留存矩阵中的单个单元格（第 dayOffset 天留存人数与比率）。
type RetentionCell struct {
	DayOffset int
	Retained  uint64
}

// RetentionRow 表示某个自然日 Cohort 的首访人数与后续逐日留存序列。
type RetentionRow struct {
	CohortDate string
	CohortSize uint64
	Cells      []RetentionCell
}

// ComputeWindowRetention 按原版 Umami getRetention.ts 的窗口口径计算 100% 集合精确留存矩阵：
// C(d) = A(d) \ union(A(0..d-1))，第 k 天留存人数 = |C(d) ∩ A(d+k)|。
// 参数 dailyDates 与 dailyActive 必须按目标时区的连续自然日升序排列且长度一致。
func ComputeWindowRetention(dailyDates []string, dailyActive []*roaring.Bitmap) []RetentionRow {
	n := len(dailyDates)
	if n == 0 || len(dailyActive) != n {
		return nil
	}

	seen := roaring.New()
	rows := make([]RetentionRow, 0, n)

	for d := 0; d < n; d++ {
		active := dailyActive[d]
		if active == nil {
			active = roaring.New()
		}
		// 窗口首访集合：当日活跃减去此前窗口内已出现访客。
		cohort := roaring.AndNot(active, seen)
		seen.Or(active)

		cohortSize := cohort.GetCardinality()
		cells := make([]RetentionCell, 0, n-d)
		for k := 0; d+k < n; k++ {
			target := dailyActive[d+k]
			var retained uint64
			if target != nil && cohortSize > 0 {
				retained = cohort.AndCardinality(target)
			}
			cells = append(cells, RetentionCell{
				DayOffset: k,
				Retained:  retained,
			})
		}

		rows = append(rows, RetentionRow{
			CohortDate: dailyDates[d],
			CohortSize: cohortSize,
			Cells:      cells,
		})
	}
	return rows
}
