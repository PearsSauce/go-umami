package domain

import (
	"time"

	"umami-go/shared/common/timewindow"
)

// RetentionBounds 在站点覆盖边界之外记录本次窗口内尚未汇总、时区不一致的情况。
type RetentionBounds struct {
	timewindow.SiteDataBounds
	PendingBatches  bool
	TimezoneChanged bool
}

// RetentionPlan 仅允许精确覆盖整个窗口的来源。缺失早期访客会改变后续队列的首次活跃日。
type RetentionPlan struct {
	Route                RetentionRoute
	MergePending         bool
	HistoryGap           bool
	DetailAvailableSince *time.Time
}

// ResolveRetentionCoverage 在同一读快照内结合明细、小时和日汇总保留范围选择来源。
func ResolveRetentionCoverage(preferred RetentionRoute, bounds RetentionBounds, siteTZ string, viewer *time.Location, start, end time.Time) RetentionPlan {
	coverage := timewindow.EvaluateDataCoverage(bounds.SiteDataBounds, siteTZ, start, end, false)
	rawAvailable := coverage.DetailCoverage == "full"
	fallback := RetentionPlan{Route: RetentionRouteHypercoreExact, HistoryGap: !rawAvailable, DetailAvailableSince: coverage.DetailAvailableSince}
	if preferred == RetentionRouteHypercoreExact || (rawAvailable && bounds.PendingBatches) {
		return fallback
	}
	if preferred == RetentionRouteSiteTZBitmap {
		// 永久累计无法拆回每日访客集合。回填中的位图也不能用于首访去重。
		archived := bounds.ArchivedBeforeDay != nil && timewindow.DayLabel(start, viewer).Before(*bounds.ArchivedBeforeDay) &&
			(bounds.ArchiveFirstDay == nil || timewindow.DayLabel(end, viewer).After(*bounds.ArchiveFirstDay))
		if !archived && !bounds.DailyBackfillPending && !bounds.TimezoneChanged && !coverage.HistoryGap {
			return RetentionPlan{Route: preferred, MergePending: bounds.PendingBatches}
		}
		if rawAvailable || !timewindow.CanUseHours(viewer, start, end) {
			return fallback
		}
	}
	if bounds.HourlyCompleteSince != nil && start.Before(*bounds.HourlyCompleteSince) {
		return fallback
	}
	// 旧库可能在记录清理水位前就丢过小时行。已有明细清理记录且无更早汇总证据时，
	// 第一个小时桶之前的空档也可能只是没有访问，不应要求查询从首次访问起算。
	if !rawAvailable {
		if bounds.EarliestHourlyAt == nil {
			return fallback
		}
		if bounds.HourlyCompleteSince == nil && start.Before(*bounds.EarliestHourlyAt) {
			if bounds.DetailCompleteSince == nil || coverage.HistoryGap || bounds.ArchivedBeforeDay != nil {
				return fallback
			}
			loc, err := time.LoadLocation(siteTZ)
			if err != nil || (bounds.EarliestDailyDay != nil && bounds.EarliestDailyDay.Before(timewindow.DayLabel(*bounds.EarliestHourlyAt, loc))) {
				return fallback
			}
		}
	}
	return RetentionPlan{Route: RetentionRouteUTCHourlySplice, MergePending: bounds.PendingBatches}
}
