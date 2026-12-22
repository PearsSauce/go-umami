package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

type RunJourneyInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Start       time.Time
	End         time.Time
	Steps       int
	StartPath   string
	EndPath     string
	Limit       int
}

// RunJourney 经多租户鉴权与只读副本事务执行用户路径流向分析（规范 §4.3）。
type RunJourney struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    reportdomain.WebsiteAccessReader
	repo      reportdomain.Repository
}

func NewRunJourney(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access reportdomain.WebsiteAccessReader,
	repo reportdomain.Repository,
) *RunJourney {
	return &RunJourney{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *RunJourney) Handle(ctx context.Context, in RunJourneyInput) (reportdomain.JourneyResult, error) {
	if !in.End.After(in.Start) {
		return reportdomain.JourneyResult{}, reportdomain.ErrInvalidTimeRange
	}
	cfg, err := reportdomain.ValidateJourneyConfig(reportdomain.JourneyConfig{
		Steps:     in.Steps,
		StartPath: in.StartPath,
		EndPath:   in.EndPath,
		Limit:     in.Limit,
	})
	if err != nil {
		return reportdomain.JourneyResult{}, err
	}

	var scope reportdomain.WebsiteScope
	if err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = q.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return reportdomain.JourneyResult{}, err
	}

	var events []reportdomain.JourneyEvent
	var coverage reportdomain.ReportCoverage
	if err := database.RunReplicaReadTx(database.WithReplicaSnapshot(ctx), q.replicaTx, func(txCtx context.Context) error {
		var coverageErr error
		coverage, coverageErr = detailCoverage(txCtx, q.repo, scope, in.Start, in.End)
		if coverageErr != nil || coverage.Coverage == reportdomain.CoverageHistoryGap {
			return coverageErr
		}
		var loadErr error
		events, loadErr = q.repo.LoadJourneyPageviews(txCtx, scope.WebsiteID, in.Start, in.End)
		return loadErr
	}); err != nil {
		return reportdomain.JourneyResult{}, err
	}

	if coverage.Coverage == reportdomain.CoverageHistoryGap {
		return reportdomain.JourneyResult{ReportCoverage: coverage, WebsiteID: scope.WebsiteID, Steps: cfg.Steps, StartPath: cfg.StartPath, EndPath: cfg.EndPath, Paths: []reportdomain.JourneyPathItem{}, Transitions: []reportdomain.JourneyTransition{}}, nil
	}
	out := reportdomain.EvaluateJourney(scope.WebsiteID, cfg, events)
	out.ReportCoverage = coverage
	return out, nil
}
