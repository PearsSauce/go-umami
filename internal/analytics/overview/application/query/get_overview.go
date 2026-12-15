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

// GetOverviewInput 定义大盘统计与按日时序读用例入参。
type GetOverviewInput struct {
	PrincipalID       uuid.UUID
	WebsiteID         uuid.UUID
	ViewerTimezone    string
	Start             time.Time
	End               time.Time
	Filters           []overviewdomain.FilterClause
	IncludeVisitStats bool
}

// GetOverview 读用例执行多租户站点鉴权、全时区精确 UV 路由决策与主从只读事务分派。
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
	if !in.End.After(in.Start) {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimeRange
	}
	sessDims, eventEqDims, hasFuzzyOrNeg, err := builder.ClassifyFilters(in.Filters)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	// 1. 主库只读事务校验多租户站点归属，并读取权威 report_timezone。
	var scope overviewdomain.WebsiteScope
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = uc.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	viewerTZ := strings.TrimSpace(in.ViewerTimezone)
	if viewerTZ == "" {
		viewerTZ = scope.ReportTimezone
	}

	route, err := overviewdomain.RouteExactUVQuery(overviewdomain.ExactUVQuerySpec{
		SiteReportTimezone: scope.ReportTimezone,
		ViewerTimezone:     viewerTZ,
		Start:              in.Start,
		End:                in.End,
		SessionDimCount:    sessDims,
		EventEqualDimCount: eventEqDims,
		HasFuzzyOrRegex:    hasFuzzyOrNeg,
	})
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	// 2. 边界对齐精校：位图层仅在边界与桶严格对齐且维度受支持时启用，否则透明回落 Hypercore 保证误差 = 0。
	route, singleDim := refineRouteForBounds(route, scope.ReportTimezone, in.Start, in.End, in.Filters)

	var out overviewdomain.OverviewResult
	switch route {
	case overviewdomain.RouteSiteTZBitmap:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QuerySiteTZBitmap(txCtx, scope.WebsiteID, scope.ReportTimezone, in.Start, in.End)
			return qErr
		})
	case overviewdomain.RouteUTCHourlySplice:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QueryUTCHourlySplice(txCtx, scope.WebsiteID, viewerTZ, in.Start, in.End, singleDim)
			return qErr
		})
	default:
		// 重型 Ad-hoc、非整点时区与多事件维组合统一经只读副本事务执行（含 30s 超时与 40001 自动重试 1 次）。
		err = database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
			var qErr error
			out, qErr = uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, viewerTZ, in.Start, in.End, in.Filters)
			if qErr != nil || !in.IncludeVisitStats {
				return qErr
			}
			vs, vErr := uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, in.Start, in.End, in.Filters)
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
	if in.IncludeVisitStats && route != overviewdomain.RouteHypercoreExact {
		var vs overviewdomain.VisitSummaryStats
		if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
			var vErr error
			vs, vErr = uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, in.Start, in.End, in.Filters)
			return vErr
		}); err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("execute visit summary stats: %w", err)
		}
		out.Stats.Visits = vs.Visits
		out.Stats.Bounces = vs.Bounces
		out.Stats.TotalDurationSec = vs.TotalDurationSec
	}
	return out, nil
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
