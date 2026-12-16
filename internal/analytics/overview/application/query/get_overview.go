package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/internal/analytics/overview/infrastructure/repository/builder"
	"umami-go/shared/infrastructure/database"
)

// GetOverviewInput 定义大盘统计与按日/按月时序读用例入参。
type GetOverviewInput struct {
	PrincipalID       uuid.UUID
	WebsiteID         uuid.UUID
	ViewerTimezone    string
	Start             time.Time
	End               time.Time
	AllTime           bool
	Filters           []overviewdomain.FilterClause
	IncludeVisitStats bool
}

// GetOverview 读用例执行多租户站点鉴权、全时区精确 UV 路由决策、归档边界保护与主从只读事务分派。
type GetOverview struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	access     overviewdomain.WebsiteAccessReader
	repo       overviewdomain.Repository
}

func NewGetOverview(
	txMgr database.TransactionManager,
	replicaMgr database.ReplicaTransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *GetOverview {
	return &GetOverview{
		txMgr:      txMgr,
		replicaMgr: replicaMgr,
		access:     access,
		repo:       repo,
	}
}

func (uc *GetOverview) Handle(ctx context.Context, in GetOverviewInput) (overviewdomain.OverviewResult, error) {
	if !in.AllTime && !in.End.After(in.Start) {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimeRange
	}
	sessDims, eventEqDims, hasFuzzyOrNeg, err := builder.ClassifyFilters(in.Filters)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	// 1. 主库只读事务校验多租户站点归属，并一次读取权威 report_timezone 与数据分层水位。
	var scope overviewdomain.WebsiteScope
	var bounds overviewdomain.SiteDataBounds
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		if authErr != nil {
			return authErr
		}
		bounds, authErr = uc.repo.QuerySiteDataBounds(txCtx, scope.WebsiteID)
		return authErr
	}); err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	viewerTZ := strings.TrimSpace(in.ViewerTimezone)
	if viewerTZ == "" {
		viewerTZ = scope.ReportTimezone
	}

	coverage := overviewdomain.EvaluateDataCoverage(bounds, scope.ReportTimezone, in.Start, in.End, in.AllTime)

	// 2. 「全部时间（All Time）」无筛选路径：直接融合永久总计基线 + 全部按日精确位图，输出 6 项核心指标与按日/按月精确序列。
	if in.AllTime && len(in.Filters) == 0 {
		var out overviewdomain.OverviewResult
		if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			out, _, qErr = uc.repo.QuerySiteLifetime(txCtx, scope.WebsiteID, scope.ReportTimezone, true)
			return qErr
		}); err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("execute all-time overview query: %w", err)
		}
		applyCoverageMetadata(&out.Stats, coverage)
		if viewerTZ != scope.ReportTimezone {
			out.Stats.TimezoneFallback = true
		}
		return out, nil
	}

	effectiveStart := in.Start
	effectiveEnd := in.End
	if in.AllTime {
		effectiveStart = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		if bounds.EarliestEventAt != nil {
			effectiveStart = bounds.EarliestEventAt.UTC()
		}
		if effectiveEnd.IsZero() || !effectiveEnd.After(effectiveStart) {
			effectiveEnd = time.Now().UTC().Add(time.Hour)
		}
	}

	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: scope.ReportTimezone,
		ViewerTimezone:     viewerTZ,
		Start:              effectiveStart,
		End:                effectiveEnd,
		SessionDimCount:    sessDims,
		EventEqualDimCount: eventEqDims,
		HasFuzzyOrRegex:    hasFuzzyOrNeg,
	})
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	// 3. 边界对齐精校：位图层仅在边界与桶严格对齐且维度受支持时启用，否则透明回落 Hypercore 保证误差 = 0。
	route, singleDim := refineRouteForBounds(route, scope.ReportTimezone, effectiveStart, effectiveEnd, in.Filters)

	// 4. 归档保护路由：当无筛选查询触及已清理明细的历史区间时，禁止回落已清空的原表或已超期的小时表，
	//    自动改走主时区日精确位图 + 永久基线并显式标记 timezone_fallback（若查看者时区异于主时区）。
	timezoneFallback := false
	if len(in.Filters) == 0 && coverage.DetailCoverage != "full" {
		hourlyMissing := route == overviewdomain.RouteUTCHourlySplice &&
			(bounds.EarliestHourlyAt == nil || effectiveStart.UTC().Before(bounds.EarliestHourlyAt.UTC()))
		if route == overviewdomain.RouteHypercoreExact || hourlyMissing {
			route = overviewdomain.RouteSiteTZBitmap
			singleDim = nil
			if viewerTZ != scope.ReportTimezone {
				timezoneFallback = true
			}
		}
	}

	var out overviewdomain.OverviewResult
	switch route {
	case overviewdomain.RouteSiteTZBitmap:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QuerySiteTZBitmap(txCtx, scope.WebsiteID, scope.ReportTimezone, effectiveStart, effectiveEnd)
			return qErr
		})
	case overviewdomain.RouteUTCHourlySplice:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QueryUTCHourlySplice(txCtx, scope.WebsiteID, viewerTZ, effectiveStart, effectiveEnd, singleDim)
			return qErr
		})
	default:
		// 重型 Ad-hoc、非整点时区与多事件维组合统一经只读副本事务执行（含 30s 超时与 40001 自动重试 1 次）。
		err = database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, viewerTZ, effectiveStart, effectiveEnd, in.Filters)
			if qErr != nil || !in.IncludeVisitStats {
				return qErr
			}
			vs, vErr := uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, effectiveStart, effectiveEnd, in.Filters)
			if vErr != nil {
				return vErr
			}
			out.Stats.Visits = vs.Visits
			out.Stats.Bounces = vs.Bounces
			out.Stats.TotalDurationSec = vs.TotalDurationSec
			return nil
		})
	}
	if err != nil {
		return overviewdomain.OverviewResult{}, fmt.Errorf("execute overview query (%s): %w", route, err)
	}

	// 当命中站点主时区日位图且已包含 6 项核心指标时，直接免除对原始事件大表的全表 visit_id 扫描；
	// 仅在跨时区小时拼接或存量未回填日行（visits=0 且有流量）时回落原始事件表补齐。
	needVisitFallback := in.IncludeVisitStats && route != overviewdomain.RouteHypercoreExact &&
		(route != overviewdomain.RouteSiteTZBitmap || (out.Stats.Visits == 0 && (out.Stats.Pageviews > 0 || out.Stats.Events > 0)))
	if needVisitFallback {
		var vs overviewdomain.VisitSummaryStats
		if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
			var vErr error
			vs, vErr = uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, effectiveStart, effectiveEnd, in.Filters)
			return vErr
		}); err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("execute visit summary stats: %w", err)
		}
		if vs.Visits > 0 || out.Stats.Visits == 0 {
			out.Stats.Visits = vs.Visits
			out.Stats.Bounces = vs.Bounces
			out.Stats.TotalDurationSec = vs.TotalDurationSec
		}
	}

	applyCoverageMetadata(&out.Stats, coverage)
	if timezoneFallback {
		out.Stats.TimezoneFallback = true
	}
	return out, nil
}

func applyCoverageMetadata(stats *overviewdomain.OverviewStats, cov overviewdomain.SiteDataCoverage) {
	stats.DetailCoverage = cov.DetailCoverage
	stats.SummarySince = cov.SummarySince
	stats.DetailAvailableSince = cov.DetailAvailableSince
	stats.ArchivedBefore = cov.ArchivedBefore
}

func refineRouteForBounds(
	route overviewdomain.QueryRoute,
	siteTZ string,
	start, end time.Time,
	filters []overviewdomain.FilterClause,
) (overviewdomain.QueryRoute, *overviewdomain.FilterClause) {
	if route == overviewdomain.RouteHypercoreExact {
		return route, nil
	}
	if !isWholeUTCHour(start) || !isWholeUTCHour(end) {
		return overviewdomain.RouteHypercoreExact, nil
	}

	if len(filters) == 0 {
		if route == overviewdomain.RouteSiteTZBitmap {
			loc, err := time.LoadLocation(siteTZ)
			if err == nil && isMidnightInLoc(start, loc) && isMidnightInLoc(end, loc) {
				return overviewdomain.RouteSiteTZBitmap, nil
			}
			return overviewdomain.RouteUTCHourlySplice, nil
		}
		return overviewdomain.RouteUTCHourlySplice, nil
	}

	if len(filters) == 1 && filters[0].Op == overviewdomain.OpEq && end.Sub(start) <= 90*24*time.Hour {
		f := filters[0]
		return overviewdomain.RouteUTCHourlySplice, &f
	}
	return overviewdomain.RouteHypercoreExact, nil
}

func isWholeUTCHour(t time.Time) bool {
	u := t.UTC()
	return u.Minute() == 0 && u.Second() == 0 && u.Nanosecond() == 0
}

func isMidnightInLoc(t time.Time, loc *time.Location) bool {
	l := t.In(loc)
	return l.Hour() == 0 && l.Minute() == 0 && l.Second() == 0 && l.Nanosecond() == 0
}
