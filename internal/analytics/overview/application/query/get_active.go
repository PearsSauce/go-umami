package query

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/shared/infrastructure/database"
)

const activeWindowMinutes = 30

// GetActive 查询近 30 分钟实时活跃精确访客数（热块只读事务）。
type GetActive struct {
	txMgr  database.TransactionManager
	access overviewdomain.WebsiteAccessReader
	repo   overviewdomain.Repository
}

func NewGetActive(
	txMgr database.TransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *GetActive {
	return &GetActive{txMgr: txMgr, access: access, repo: repo}
}

func (uc *GetActive) Handle(ctx context.Context, principalID, websiteID uuid.UUID, now time.Time) (overviewdomain.ActiveVisitors, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var count uint64
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		scope, err := uc.access.AuthorizeWebsite(txCtx, principalID, websiteID)
		if err != nil {
			return err
		}
		count, err = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
		return err
	}); err != nil {
		return overviewdomain.ActiveVisitors{}, fmt.Errorf("query active visitors: %w", err)
	}
	return overviewdomain.ActiveVisitors{
		WebsiteID:     websiteID,
		Visitors:      count,
		WindowMinutes: activeWindowMinutes,
	}, nil
}
