package query

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/internal/analytics/overview/infrastructure/repository/builder"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/database"
)

const sharedOverviewCacheTTL = 30 * time.Second

// GetSharedOverviewInput 为公开只读分享页数据查询入参。
type GetSharedOverviewInput struct {
	ShareID        string
	ViewerTimezone string
	Start          time.Time
	End            time.Time
	Now            time.Time
	Filters        []overviewdomain.FilterClause
}

// GetSharedOverview 服务 GET /api/share/:slug/overview：
// 严格只读，通过 share_id 解析站点并复用三路线 100% 精确 UV 引擎，绝不返回个体会话/事件明细或租户 ID。
type GetSharedOverview struct {
	txMgr      database.TransactionManager
	replicaMgr database.ReplicaTransactionManager
	shares     overviewdomain.ShareSiteAccessReader
	repo       overviewdomain.Repository
	cacheStore cache.Store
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

// WithCacheStore 挂载公开只读分享页 30 秒短缓存（严格在数据库事务外读写，分享关闭或站点重置后主动失效）。
func (uc *GetSharedOverview) WithCacheStore(store cache.Store) *GetSharedOverview {
	uc.cacheStore = store
	return uc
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

	// 公开分享接口仅允许按脱敏聚合地理维度（country/region/city）执行等值筛选，拒绝正则与私有字段探测。
	var filters []overviewdomain.FilterClause
	for _, f := range in.Filters {
		col := strings.TrimSpace(f.Column)
		val := strings.TrimSpace(f.Value)
		if val == "" {
			continue
		}
		if f.Op != overviewdomain.OpEq || (col != "country" && col != "region" && col != "city") {
			return overviewdomain.SharedOverviewResult{}, overviewdomain.ErrUnsupportedFilter
		}
		filters = append(filters, overviewdomain.FilterClause{Column: col, Op: overviewdomain.OpEq, Value: val})
	}

	sessDims, eventEqDims, hasFuzzyOrNeg, err := builder.ClassifyFilters(filters)
	if err != nil {
		return overviewdomain.SharedOverviewResult{}, err
	}

	cacheKey := buildSharedOverviewCacheKey(shareID, strings.TrimSpace(in.ViewerTimezone), in.Start, in.End, filters)
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		cCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		cached, hit, cErr := cache.GetJSON[overviewdomain.SharedOverviewResult](cCtx, uc.cacheStore, cacheKey)
		cancel()
		if cErr == nil && hit {
			return cached, nil
		}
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
		SessionDimCount:    sessDims,
		EventEqualDimCount: eventEqDims,
		HasFuzzyOrRegex:    hasFuzzyOrNeg,
	})
	if err != nil {
		return overviewdomain.SharedOverviewResult{}, err
	}
	route, singleDim := refineRouteForBounds(route, scope.ReportTimezone, in.Start, in.End, filters)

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
			overviewRes, qErr = uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, viewerTZ, in.Start, in.End, filters)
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

	var topPages, countries, regions, cities []overviewdomain.MetricItem
	var visitStats overviewdomain.VisitSummaryStats
	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var mErr error
		visitStats, mErr = uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, in.Start, in.End, filters)
		if mErr != nil {
			return mErr
		}
		topPages, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "url_path", in.Start, in.End, filters, 10)
		if mErr != nil {
			return mErr
		}
		// 地理分布总览保持全窗基线，便于公开访客在地图与排行卡片上直接切换不同国家或省市。
		countries, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "country", in.Start, in.End, nil, 60)
		if mErr != nil {
			return mErr
		}
		regions, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "region", in.Start, in.End, nil, 80)
		if mErr != nil {
			return mErr
		}
		cities, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "city", in.Start, in.End, nil, 80)
		return mErr
	}); err != nil {
		return overviewdomain.SharedOverviewResult{}, fmt.Errorf("query shared overview breakdowns: %w", err)
	}

	overviewRes.Stats.Visits = visitStats.Visits
	overviewRes.Stats.Bounces = visitStats.Bounces
	overviewRes.Stats.TotalDurationSec = visitStats.TotalDurationSec

	res := overviewdomain.SharedOverviewResult{
		Website:   scope,
		Stats:     overviewRes.Stats,
		Series:    overviewRes.Series,
		Active:    activeCount,
		TopPages:  topPages,
		Countries: countries,
		Regions:   regions,
		Cities:    cities,
	}
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		wCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_ = cache.SetJSON(wCtx, uc.cacheStore, cacheKey, res, sharedOverviewCacheTTL)
		cancel()
	}
	return res, nil
}

func buildSharedOverviewCacheKey(shareID, viewerTZ string, start, end time.Time, filters []overviewdomain.FilterClause) string {
	parts := make([]string, 0, len(filters)+3)
	parts = append(parts, viewerTZ, start.UTC().Truncate(time.Minute).Format(time.RFC3339), end.UTC().Truncate(time.Minute).Format(time.RFC3339))
	if len(filters) > 0 {
		fStrs := make([]string, 0, len(filters))
		for _, f := range filters {
			fStrs = append(fStrs, f.Column+"="+f.Value)
		}
		sort.Strings(fStrs)
		parts = append(parts, fStrs...)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return "share:overview:" + shareID + ":" + hex.EncodeToString(sum[:12])
}
