package query

import (
	"context"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

type RunRetentionInput struct {
	PrincipalID    uuid.UUID
	WebsiteID      uuid.UUID
	ViewerTimezone string
	Start          time.Time
	End            time.Time
	MaxDays        int
}

// RunRetention 按全时区三层精确位图路由计算 100% 精确窗口队列留存（误差 = 0）。
type RunRetention struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    reportdomain.WebsiteAccessReader
	repo      reportdomain.Repository
}

func NewRunRetention(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access reportdomain.WebsiteAccessReader,
	repo reportdomain.Repository,
) *RunRetention {
	return &RunRetention{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *RunRetention) Handle(ctx context.Context, in RunRetentionInput) (reportdomain.RetentionResult, error) {
	var scope reportdomain.WebsiteScope
	if err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = q.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return reportdomain.RetentionResult{}, err
	}

	preferred, effectiveTZ, err := reportdomain.DecideRetentionRoute(scope.ReportTimezone, in.ViewerTimezone, in.Start, in.End)
	if err != nil {
		return reportdomain.RetentionResult{}, err
	}
	loc, err := time.LoadLocation(effectiveTZ)
	if err != nil {
		return reportdomain.RetentionResult{}, reportdomain.ErrInvalidTimezone
	}
	var plan reportdomain.RetentionPlan
	var dayBitmaps map[string]*roaring.Bitmap
	if err := database.RunReplicaReadTx(database.WithReplicaSnapshot(ctx), q.replicaTx, func(txCtx context.Context) error {
		bounds, err := q.repo.GetRetentionBounds(txCtx, scope.WebsiteID, scope.ReportTimezone, in.Start, in.End)
		if err != nil {
			return err
		}
		plan = reportdomain.ResolveRetentionCoverage(preferred, bounds, scope.ReportTimezone, loc, in.Start, in.End)
		if plan.HistoryGap {
			return nil
		}

		load := q.repo.LoadHypercoreDailyBitmaps
		switch plan.Route {
		case reportdomain.RetentionRouteSiteTZBitmap:
			load = q.repo.LoadSiteTZDailyBitmaps
		case reportdomain.RetentionRouteUTCHourlySplice:
			load = q.repo.LoadUTCHourlySplicedBitmaps
		}
		dayBitmaps, err = load(txCtx, scope.WebsiteID, effectiveTZ, in.Start, in.End)
		if err != nil || !plan.MergePending {
			return err
		}
		pending, err := q.repo.LoadPendingRetentionBitmaps(txCtx, scope.WebsiteID, effectiveTZ, in.Start, in.End)
		if err != nil {
			return err
		}
		for day, bm := range pending {
			if existing := dayBitmaps[day]; existing != nil {
				existing.Or(bm)
			} else {
				dayBitmaps[day] = bm
			}
		}
		return nil
	}); err != nil {
		return reportdomain.RetentionResult{}, err
	}

	if plan.HistoryGap {
		result := reportdomain.ComputeExactRetention(scope.WebsiteID, effectiveTZ, plan.Route, nil, nil, in.MaxDays)
		result.Coverage = reportdomain.CoverageHistoryGap
		result.DetailAvailableSince = plan.DetailAvailableSince
		return result, nil
	}
	orderedDays := reportdomain.EnumerateLocalDays(in.Start, in.End, loc)
	return reportdomain.ComputeExactRetention(scope.WebsiteID, effectiveTZ, plan.Route, orderedDays, dayBitmaps, in.MaxDays), nil
}
