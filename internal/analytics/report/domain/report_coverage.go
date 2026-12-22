package domain

import (
	"time"

	"umami-go/shared/common/timewindow"
)

// ReportCoverage 描述统计窗口。归因回溯窗口单独判定，避免丢弃仍可精确计算的转化数。
type ReportCoverage struct {
	Coverage             string     `json:"coverage"`
	DetailAvailableSince *time.Time `json:"detail_available_since,omitempty"`
}

// ResolveReportCoverage 明细类报表需要完整的事件顺序，日、小时聚合无法替代已清理的触点。
func ResolveReportCoverage(bounds timewindow.SiteDataBounds, siteTZ string, start, end time.Time) ReportCoverage {
	data := timewindow.EvaluateDataCoverage(bounds, siteTZ, start, end, false)
	out := ReportCoverage{Coverage: CoverageFull, DetailAvailableSince: data.DetailAvailableSince}
	if data.DetailCoverage != "full" {
		out.Coverage = CoverageHistoryGap
	}
	return out
}
