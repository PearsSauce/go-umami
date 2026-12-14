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

	route, effectiveTZ, err := reportdomain.DecideRetentionRoute(scope.ReportTimezone, in.ViewerTimezone, in.Start, in.End)
	if err != nil {
		return reportdomain.RetentionResult{}, err
	}
	loc, err := time.LoadLocation(effectiveTZ)
	if err != nil {
		return reportdomain.RetentionResult{}, reportdomain.ErrInvalidTimezone
	}
	orderedDays := reportdomain.EnumerateLocalDays(in.Start, in.End, loc)

	var dayBitmaps map[string]*roaring.Bitmap
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		var loadErr error
		switch route {
		case reportdomain.RetentionRouteSiteTZBitmap:
			dayBitmaps, loadErr = q.repo.LoadSiteTZDailyBitmaps(txCtx, scope.WebsiteID, scope.ReportTimezone, in.Start, in.End)
		case reportdomain.RetentionRouteUTCHourlySplice:
			dayBitmaps, loadErr = q.repo.LoadUTCHourlySplicedBitmaps(txCtx, scope.WebsiteID, effectiveTZ, in.Start, in.End)
		default:
			dayBitmaps, loadErr = q.repo.LoadHypercoreDailyBitmaps(txCtx, scope.WebsiteID, effectiveTZ, in.Start, in.End)
		}
		return loadErr
	}); err != nil {
		return reportdomain.RetentionResult{}, err
	}

	return reportdomain.ComputeExactRetention(scope.WebsiteID, effectiveTZ, route, orderedDays, dayBitmaps, in.MaxDays), nil
}
