package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/shared/infrastructure/database"
)

// GetSharedOverviewInput 为公开只读分享页数据查询入参。
type GetSharedOverviewInput struct {
	ShareID        string
	ViewerTimezone string
	Start          time.Time
	End            time.Time
	Now            time.Time
}

// GetSharedOverview 服务 GET /api/share/:slug/overview：
// 严格只读，通过 share_id 解析站点并复用三路线 100% 精确 UV 引擎，绝不返回个体会话/事件明细或租户 ID。
type GetSharedOverview struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	shares     overviewdomain.ShareSiteAccessReader
	repo       overviewdomain.Repository
}

func NewGetSharedOverview(
	txMgr database.TransactionManager,
	replicaMgr database.ReplicaTransactionManager,
	shares overviewdomain.ShareSiteAccessReader,
	repo overviewdomain.Repository,
) *GetSharedOverview {
	return &GetSharedOverview{
		txMgr:      txMgr,
		replicaMgr: replicaMgr,
		shares:     shares,
		repo:       repo,
	}
}

func (uc *GetSharedOverview) Handle(ctx context.Context, in GetSharedOverviewInput) (overviewdomain.SharedOverviewResult, error) {
	shareID := strings.TrimSpace(in.ShareID)
	if shareID == "" {
		return overviewdomain.SharedOverviewResult{}, overviewdomain.ErrWebsiteNotFound
	}
	if !in.End.After(in.Start) {
		return overviewdomain.SharedOverviewResult{}, overviewdomain.ErrInvalidTimeRange
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var scope overviewdomain.ShareScope
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.shares.ResolveByShareID(txCtx, shareID)
		return err
	}); err != nil {
		return overviewdomain.SharedOverviewResult{}, err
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
	})
	if err != nil {
		return overviewdomain.SharedOverviewResult{}, err
	}
	route, singleDim := refineRouteForBounds(route, scope.ReportTimezone, in.Start, in.End, nil)

	var overviewRes overviewdomain.OverviewResult
	var activeCount uint64
	switch route {
	case overviewdomain.RouteSiteTZBitmap:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			overviewRes, qErr = uc.repo.QuerySiteTZBitmap(txCtx, scope.WebsiteID, scope.ReportTimezone, in.Start, in.End)
			if qErr != nil {
				return qErr
			}
			activeCount, qErr = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
			return qErr
		})
	case overviewdomain.RouteUTCHourlySplice:
		err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
			var qErr error
			overviewRes, qErr = uc.repo.QueryUTCHourlySplice(txCtx, scope.WebsiteID, viewerTZ, in.Start, in.End, singleDim)
			if qErr != nil {
				return qErr
			}
			activeCount, qErr = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
			return qErr
		})
	default:
		err = database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
			var qErr error
			overviewRes, qErr = uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, viewerTZ, in.Start, in.End, nil)
			if qErr != nil {
				return qErr
			}
			activeCount, qErr = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
			return qErr
		})
	}
	if err != nil {
		return overviewdomain.SharedOverviewResult{}, fmt.Errorf("query shared overview (%s): %w", route, err)
	}

	var topPages []overviewdomain.MetricItem
	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var mErr error
		topPages, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "url_path", in.Start, in.End, nil, 10)
		return mErr
	}); err != nil {
		return overviewdomain.SharedOverviewResult{}, fmt.Errorf("query shared top pages: %w", err)
	}

	return overviewdomain.SharedOverviewResult{
		Website:  scope,
		Stats:    overviewRes.Stats,
		Series:   overviewRes.Series,
		Active:   activeCount,
		TopPages: topPages,
	}, nil
}
