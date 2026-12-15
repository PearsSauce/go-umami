package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

type RunGoalsInput struct {
	PrincipalID uuid.UUID
	WebsiteID   uuid.UUID
	Start       time.Time
	End         time.Time
	Goals       []reportdomain.GoalSpec
}

// RunGoals 经多租户鉴权与只读副本事务执行多转化目标精确达成率分析（规范 §4.3）。
type RunGoals struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    reportdomain.WebsiteAccessReader
	repo      reportdomain.Repository
}

func NewRunGoals(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access reportdomain.WebsiteAccessReader,
	repo reportdomain.Repository,
) *RunGoals {
	return &RunGoals{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *RunGoals) Handle(ctx context.Context, in RunGoalsInput) (reportdomain.GoalsResult, error) {
	if !in.End.After(in.Start) {
		return reportdomain.GoalsResult{}, reportdomain.ErrInvalidTimeRange
	}
	specs, paths, eventNames, err := reportdomain.ValidateGoals(in.Goals)
	if err != nil {
		return reportdomain.GoalsResult{}, err
	}

	var scope reportdomain.WebsiteScope
	if err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		var authErr error
		scope, authErr = q.access.AuthorizeWebsite(txCtx, in.PrincipalID, in.WebsiteID)
		return authErr
	}); err != nil {
		return reportdomain.GoalsResult{}, err
	}

	var totalVisitors int64
	var rows []reportdomain.GoalCountRow
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		var queryErr error
		totalVisitors, rows, queryErr = q.repo.QueryGoalsSummary(txCtx, scope.WebsiteID, in.Start, in.End, paths, eventNames)
		return queryErr
	}); err != nil {
		return reportdomain.GoalsResult{}, err
	}

	return reportdomain.EvaluateGoals(scope.WebsiteID, totalVisitors, specs, rows), nil
}
