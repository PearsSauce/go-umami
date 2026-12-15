package query

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/infrastructure/database"
)

// GetExperience 承载 Error Tracking 与 Core Web Vitals 查询用例。
type GetExperience struct {
	primaryTx database.TransactionManager
	replicaTx database.ReplicaTransactionManager
	access    expdomain.WebsiteAccessReader
	repo      expdomain.Repository
}

func NewGetExperience(
	primaryTx database.TransactionManager,
	replicaTx database.ReplicaTransactionManager,
	access expdomain.WebsiteAccessReader,
	repo expdomain.Repository,
) *GetExperience {
	return &GetExperience{
		primaryTx: primaryTx,
		replicaTx: replicaTx,
		access:    access,
		repo:      repo,
	}
}

func (q *GetExperience) HandleListErrorIssues(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	status string,
	start, end time.Time,
	limit int32,
) ([]expdomain.ErrorIssueItem, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	filterStatus := strings.ToLower(strings.TrimSpace(status))
	if filterStatus != "" && filterStatus != "all" {
		validated, vErr := expdomain.ValidateIssueStatus(filterStatus)
		if vErr != nil {
			return nil, vErr
		}
		filterStatus = validated
	} else {
		filterStatus = ""
	}

	var items []expdomain.ErrorIssueItem
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListErrorIssues(txCtx, scope.WebsiteID, filterStatus, start, end, limit)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *GetExperience) HandleListErrorEvents(
	ctx context.Context,
	principalID, websiteID, issueID uuid.UUID,
	limit int32,
) ([]expdomain.ErrorEventItem, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return nil, err
	}
	var items []expdomain.ErrorEventItem
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListErrorEvents(txCtx, scope.WebsiteID, issueID, limit)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *GetExperience) HandleGetVitals(
	ctx context.Context,
	principalID, websiteID uuid.UUID,
	urlPath string,
	start, end time.Time,
) (expdomain.VitalsReport, error) {
	scope, err := q.authorize(ctx, principalID, websiteID)
	if err != nil {
		return expdomain.VitalsReport{}, err
	}
	cleanURL := strings.TrimSpace(urlPath)

	var metrics []expdomain.VitalMetricSummary
	var paths []expdomain.VitalPathBreakdown
	if err := database.RunReplicaReadTx(ctx, q.replicaTx, func(txCtx context.Context) error {
		m, mErr := q.repo.GetVitalsSummary(txCtx, scope.WebsiteID, cleanURL, start, end)
		if mErr != nil {
			return mErr
		}
		metrics = m
		p, pErr := q.repo.ListVitalsByPath(txCtx, scope.WebsiteID, start, end, 20)
		if pErr != nil {
			return pErr
		}
		paths = p
		return nil
	}); err != nil {
		return expdomain.VitalsReport{}, err
	}

	var totalSamples int64
	for _, m := range metrics {
		totalSamples += m.Samples
	}
	return expdomain.VitalsReport{
		WebsiteID:    scope.WebsiteID,
		URLPath:      cleanURL,
		TotalSamples: totalSamples,
		Metrics:      metrics,
		Paths:        paths,
	}, nil
}

func (q *GetExperience) authorize(ctx context.Context, principalID, websiteID uuid.UUID) (expdomain.WebsiteScope, error) {
	var scope expdomain.WebsiteScope
	err := database.RunReadTx(ctx, q.primaryTx, func(txCtx context.Context) error {
		s, authErr := q.access.AuthorizeWebsite(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		scope = s
		return nil
	})
	return scope, err
}
