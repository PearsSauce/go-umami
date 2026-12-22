package query

import (
	"context"
	"time"

	reportdomain "umami-go/internal/analytics/report/domain"
)

// detailCoverage 与明细查询共用副本快照，防止两条语句之间的清理把缺失历史误判为无访问。
func detailCoverage(ctx context.Context, repo reportdomain.Repository, scope reportdomain.WebsiteScope, start, end time.Time) (reportdomain.ReportCoverage, error) {
	bounds, err := repo.GetRetentionBounds(ctx, scope.WebsiteID, scope.ReportTimezone, start, end)
	if err != nil {
		return reportdomain.ReportCoverage{}, err
	}
	return reportdomain.ResolveReportCoverage(bounds.SiteDataBounds, scope.ReportTimezone, start, end), nil
}
