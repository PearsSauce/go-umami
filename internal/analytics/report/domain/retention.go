package domain

import (
	"fmt"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"

	"umami-go/shared/common/timewindow"
)

const (
	CoverageFull       = "full"
	CoverageHistoryGap = "history_gap"
)

// RetentionCell 表示某个队列日 d 在第 offset 天（d + offset）的精确留存访客数与留存率。
type RetentionCell struct {
	DayOffset int     `json:"day_offset"`
	Visitors  uint64  `json:"visitors"`
	Rate      float64 `json:"rate"`
}

// RetentionRow 表示单一自然日首次活跃队列（Cohort）的逐日精确留存行。
type RetentionRow struct {
	Date       string          `json:"date"`
	CohortSize uint64          `json:"cohort_size"`
	Retention  []RetentionCell `json:"retention"`
}

// RetentionResult 仅在 Coverage 为 full 时返回留存矩阵。历史缺失时 Rows 是空数组。
type RetentionResult struct {
	WebsiteID            uuid.UUID      `json:"website_id"`
	Timezone             string         `json:"timezone"`
	RouteUsed            RetentionRoute `json:"route_used"`
	MaxDays              int            `json:"max_days"`
	Rows                 []RetentionRow `json:"rows"`
	Coverage             string         `json:"coverage"`
	DetailAvailableSince *time.Time     `json:"detail_available_since,omitempty"`
}

// DecideRetentionRoute 依据查看者时区与站点主报表时区决定精确位图加载路线（与 overview 路线判据一致）。
func DecideRetentionRoute(siteTZ, viewerTZ string, start, end time.Time) (RetentionRoute, string, error) {
	if viewerTZ == "" {
		viewerTZ = siteTZ
	}
	viewerLoc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return "", "", fmt.Errorf("%w: %s", ErrInvalidTimezone, viewerTZ)
	}
	if !end.After(start) {
		return "", "", ErrInvalidTimeRange
	}
	if viewerTZ == siteTZ && timewindow.StartsLocalDay(start, viewerLoc) && timewindow.StartsLocalDay(end, viewerLoc) {
		return RetentionRouteSiteTZBitmap, viewerTZ, nil
	}
	if timewindow.CanUseHours(viewerLoc, start, end) {
		return RetentionRouteUTCHourlySplice, viewerTZ, nil
	}
	return RetentionRouteHypercoreExact, viewerTZ, nil
}

// EnumerateLocalDays 生成 [start, end) 在目标时区 viewerLoc 下覆盖的全部有序 YYYY-MM-DD 自然日清单。
func EnumerateLocalDays(start, end time.Time, viewerLoc *time.Location) []string {
	// 在日历标签上逐日推进，避免夏令时跳过当地午夜时 AddDate 退回同一天。
	cur := timewindow.DayLabel(start, viewerLoc)
	endDay := timewindow.DayLabel(end.Add(-time.Nanosecond), viewerLoc)

	var days []string
	for !cur.After(endDay) {
		days = append(days, cur.Format(time.DateOnly))
		cur = cur.AddDate(0, 0, 1)
	}
	return days
}

// ComputeExactRetention 基于每日精确 RoaringBitmap 执行窗口首次活跃队列留存计算（误差 = 0）。
// 数学定义：Cohort(d) = DayBM(d) \ Union(DayBM(0..d-1))；Retained(d, k) = |Cohort(d) ∩ DayBM(d+k)|。
func ComputeExactRetention(
	websiteID uuid.UUID,
	timezone string,
	route RetentionRoute,
	orderedDays []string,
	dayBitmaps map[string]*roaring.Bitmap,
	maxDays int,
) RetentionResult {
	if maxDays <= 0 {
		maxDays = 7
	}
	if maxDays > 31 {
		maxDays = 31
	}

	seenPrior := roaring.New()
	rows := make([]RetentionRow, 0, len(orderedDays))

	for i, day := range orderedDays {
		dayBM := dayBitmaps[day]
		var cohort *roaring.Bitmap
		if dayBM != nil {
			cohort = dayBM.Clone()
			cohort.AndNot(seenPrior)
			seenPrior.Or(dayBM)
		} else {
			cohort = roaring.New()
		}

		cohortSize := cohort.GetCardinality()
		cells := make([]RetentionCell, 0, maxDays+1)
		for offset := 0; offset <= maxDays && i+offset < len(orderedDays); offset++ {
			targetDay := orderedDays[i+offset]
			var retained uint64
			if cohortSize > 0 {
				if offset == 0 {
					retained = cohortSize
				} else if targetBM := dayBitmaps[targetDay]; targetBM != nil {
					retained = cohort.AndCardinality(targetBM)
				}
			}
			var rate float64
			if cohortSize > 0 {
				rate = round2(float64(retained) * 100 / float64(cohortSize))
			}
			cells = append(cells, RetentionCell{
				DayOffset: offset,
				Visitors:  retained,
				Rate:      rate,
			})
		}

		rows = append(rows, RetentionRow{
			Date:       day,
			CohortSize: cohortSize,
			Retention:  cells,
		})
	}

	return RetentionResult{
		WebsiteID: websiteID,
		Timezone:  timezone,
		RouteUsed: route,
		MaxDays:   maxDays,
		Rows:      rows,
		Coverage:  CoverageFull,
	}
}
