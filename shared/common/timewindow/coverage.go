package timewindow

import "time"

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
