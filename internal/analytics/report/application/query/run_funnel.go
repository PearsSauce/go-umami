package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

type RunFunnelInput struct {
	PrincipalID   uuid.UUID
	WebsiteID     uuid.UUID
	Start         time.Time
	End           time.Time
	WindowMinutes int
	Steps         []reportdomain.FunnelStep
}

// RunFunnel 经多租户鉴权与只读副本事务执行精确窗口多步转化漏斗计算（规范 §4.3）。
type RunFunnel struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    reportdomain.WebsiteAccessReader
	repo      reportdomain.Repository
}

func NewRunFunnel(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access reportdomain.WebsiteAccessReader,
	repo reportdomain.Repository,
) *RunFunnel {
	return &RunFunnel{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *RunFunnel) Handle(ctx context.Context, in RunFunnelInput) (reportdomain.FunnelResult, error) {
	if !in.End.After(in.Start) {
		return reportdomain.FunnelResult{}, reportdomain.ErrInvalidTimeRange
	}
	steps, paths, eventNames, window, err := reportdomain.ValidateFunnelSteps(in.Steps, in.WindowMinutes)
	if err != nil {
		return reportdomain.FunnelResult{}, err
	}

	var scope reportdomain.WebsiteScope
	if err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = q.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return reportdomain.FunnelResult{}, err
	}

	var events []reportdomain.FunnelEvent
	var coverage reportdomain.ReportCoverage
	if err := database.RunReplicaReadTx(database.WithReplicaSnapshot(ctx), q.replicaTx, func(txCtx context.Context) error {
		var coverageErr error
		coverage, coverageErr = detailCoverage(txCtx, q.repo, scope, in.Start, in.End)
		if coverageErr != nil || coverage.Coverage == reportdomain.CoverageHistoryGap {
			return coverageErr
		}
		var loadErr error
		events, loadErr = q.repo.LoadFunnelEvents(txCtx, scope.WebsiteID, in.Start, in.End, paths, eventNames)
		return loadErr
	}); err != nil {
		return reportdomain.FunnelResult{}, err
	}

	if coverage.Coverage == reportdomain.CoverageHistoryGap {
		return reportdomain.FunnelResult{ReportCoverage: coverage, WebsiteID: scope.WebsiteID, Steps: []reportdomain.FunnelStepResult{}, WindowMinutes: int(window / time.Minute)}, nil
	}
	out := reportdomain.EvaluateFunnel(scope.WebsiteID, steps, window, events)
	out.ReportCoverage = coverage
	return out, nil
}
