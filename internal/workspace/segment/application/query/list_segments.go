package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	segmentdomain "umami-go/internal/workspace/segment/domain"
	"umami-go/shared/infrastructure/database"
)

// ListSegments 承载站点分段、Cohort 与时间线标注的只读查询用例（全四级团队角色可读）。
type ListSegments struct {
	txMgr  database.TransactionManager
	access segmentdomain.WebsitePermissionReader
	repo   segmentdomain.Repository
}

func NewListSegments(
	txMgr database.TransactionManager,
	access segmentdomain.WebsitePermissionReader,
	repo segmentdomain.Repository,
) *ListSegments {
	return &ListSegments{txMgr: txMgr, access: access, repo: repo}
}

func (q *ListSegments) HandleSegments(ctx context.Context, principalID, websiteID uuid.UUID, rawKind string) ([]segmentdomain.Segment, error) {
	kind, err := segmentdomain.ParseKind(rawKind, true)
	if err != nil {
		return nil, err
	}
	var items []segmentdomain.Segment
	if err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		level, authErr := q.access.CheckWebsiteAccess(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessRead {
			return segmentdomain.ErrWebsiteForbidden
		}
		rows, listErr := q.repo.ListSegments(txCtx, websiteID, kind)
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

func (q *ListSegments) HandleAnnotations(ctx context.Context, principalID, websiteID uuid.UUID, startDate, endDate time.Time) ([]segmentdomain.Annotation, error) {
	var items []segmentdomain.Annotation
	if err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		level, authErr := q.access.CheckWebsiteAccess(txCtx, principalID, websiteID)
		if authErr != nil {
			return authErr
		}
		if level < segmentdomain.AccessRead {
			return segmentdomain.ErrWebsiteForbidden
		}
		rows, listErr := q.repo.ListAnnotations(txCtx, websiteID, startDate, endDate)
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
