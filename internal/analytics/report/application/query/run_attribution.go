package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

type RunAttributionInput struct {
	PrincipalID  uuid.UUID
	WebsiteID    uuid.UUID
	Start        time.Time
	End          time.Time
	Model        reportdomain.AttributionModel
	Channel      reportdomain.AttributionChannel
	GoalType     reportdomain.StepType
	GoalValue    string
	LookbackDays int
}

// RunAttribution 在只读副本事务内执行首触点 / 末触点多模型渠道转化归因。
type RunAttribution struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    reportdomain.WebsiteAccessReader
	repo      reportdomain.Repository
}

func NewRunAttribution(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access reportdomain.WebsiteAccessReader,
	repo reportdomain.Repository,
) *RunAttribution {
	return &RunAttribution{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *RunAttribution) Handle(ctx context.Context, in RunAttributionInput) (reportdomain.AttributionResult, error) {
	if !in.End.After(in.Start) {
		return reportdomain.AttributionResult{}, reportdomain.ErrInvalidTimeRange
	}
	model, channel, goal, lookbackDays, err := reportdomain.ValidateAttributionParams(
		in.Model, in.Channel, in.GoalType, in.GoalValue, in.LookbackDays,
	)
	if err != nil {
		return reportdomain.AttributionResult{}, err
	}

	var scope reportdomain.WebsiteScope
	if err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = q.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return reportdomain.AttributionResult{}, err
	}

	lookbackStart := in.Start.Add(-time.Duration(lookbackDays) * 24 * time.Hour)
	var events []reportdomain.AttributionEvent
	var coverage reportdomain.ReportCoverage
	if err := database.RunReplicaReadTx(database.WithReplicaSnapshot(ctx), q.replicaTx, func(txCtx context.Context) error {
		var coverageErr error
		coverage, coverageErr = detailCoverage(txCtx, q.repo, scope, in.Start, in.End)
		if coverageErr != nil || coverage.Coverage == reportdomain.CoverageHistoryGap {
			return coverageErr
		}
		var loadErr error
		events, loadErr = q.repo.LoadAttributionEvents(txCtx, scope.WebsiteID, lookbackStart, in.End)
		return loadErr
	}); err != nil {
		return reportdomain.AttributionResult{}, err
	}

	return reportdomain.ComputeAttributionWithCoverage(scope.WebsiteID, model, channel, goal, in.Start, in.End, lookbackDays, events, coverage), nil
}
