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
	AllTime        bool
	Now            time.Time
	Filters        []overviewdomain.FilterClause
}

// GetSharedOverview 服务 GET /api/share/:slug/overview：
// 严格只读，通过 share_id 解析站点并复用三路线 100% 精确 UV 引擎与永久总计基线，绝不返回个体会话/事件明细或租户 ID。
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
	if !in.AllTime && !in.End.After(in.Start) {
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

	cacheKey := buildSharedOverviewCacheKey(shareID, strings.TrimSpace(in.ViewerTimezone), in.Start, in.End, in.AllTime, filters)
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		cCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		cached, hit, cErr := cache.GetJSON[overviewdomain.SharedOverviewResult](cCtx, uc.cacheStore, cacheKey)
		cancel()
		if cErr == nil && hit {
			return cached, nil
		}
	}

	var scope overviewdomain.ShareScope
	var bounds overviewdomain.SiteDataBounds
	var lifetime overviewdomain.SiteLifetimeTotals
	var lifetimeRes overviewdomain.OverviewResult
	var activeCount uint64
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var rErr error
		scope, rErr = uc.shares.ResolveByShareID(txCtx, shareID)
		if rErr != nil {
			return rErr
		}
		bounds, rErr = uc.repo.QuerySiteDataBounds(txCtx, scope.WebsiteID)
		if rErr != nil {
			return rErr
		}
		lifetimeRes, lifetime, rErr = uc.repo.QuerySiteLifetime(txCtx, scope.WebsiteID, scope.ReportTimezone, in.AllTime && len(filters) == 0)
		if rErr != nil {
			return rErr
		}
		activeCount, rErr = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
		return rErr
	}); err != nil {
		return overviewdomain.SharedOverviewResult{}, err
	}

	viewerTZ := strings.TrimSpace(in.ViewerTimezone)
	if viewerTZ == "" {
		viewerTZ = scope.ReportTimezone
	}

	coverage := overviewdomain.EvaluateDataCoverage(bounds, scope.ReportTimezone, in.Start, in.End, in.AllTime)
	lifetimeCov := overviewdomain.EvaluateDataCoverage(bounds, scope.ReportTimezone, time.Time{}, time.Time{}, true)
	lifetime.HasArchivedHistory = lifetimeCov.HasArchivedHistory
	lifetime.DetailAvailableSince = lifetimeCov.DetailAvailableSince
	if lifetime.FirstDay == "" {
		lifetime.FirstDay = lifetimeCov.SummarySince
	}
	if lifetime.ArchivedBefore == "" {
		lifetime.ArchivedBefore = lifetimeCov.ArchivedBefore
	}

	effectiveStart := in.Start
	effectiveEnd := in.End
	if in.AllTime {
		effectiveStart = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		if bounds.EarliestEventAt != nil {
			effectiveStart = bounds.EarliestEventAt.UTC()
		}
		effectiveEnd = now.Add(time.Hour)
	}

	var overviewRes overviewdomain.OverviewResult
	var route overviewdomain.QueryRoute
	timezoneFallback := false

	if in.AllTime && len(filters) == 0 {
		overviewRes = lifetimeRes
		route = overviewRes.Stats.RouteUsed
		if viewerTZ != scope.ReportTimezone {
			timezoneFallback = true
		}
	} else {
		dimOverflow := false
		if len(filters) == 1 && filters[0].Op == overviewdomain.OpEq {
			if meta, ok := builder.LookupColumn(filters[0].Column); ok && meta.DimType > 0 {
				if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
					var oErr error
					dimOverflow, oErr = uc.repo.HasDimHourlyOverflow(txCtx, scope.WebsiteID, meta.DimType, effectiveStart.UTC().Truncate(time.Hour), effectiveEnd.UTC())
					return oErr
				}); err != nil {
					return overviewdomain.SharedOverviewResult{}, fmt.Errorf("check shared dim hourly overflow: %w", err)
				}
			}
		}
		decision, decErr := overviewdomain.ResolveOverviewRoute(overviewdomain.OverviewRouteInput{
			SiteReportTimezone:     scope.ReportTimezone,
			ViewerTimezone:         viewerTZ,
			Start:                  effectiveStart,
			End:                    effectiveEnd,
			Filters:                filters,
			SessionDimCount:        sessDims,
			EventEqualDimCount:     eventEqDims,
			HasFuzzyOrRegex:        hasFuzzyOrNeg,
			DimCardinalityExceeded: dimOverflow,
			Bounds:                 bounds,
			Coverage:               coverage,
		})
		if decErr != nil {
			return overviewdomain.SharedOverviewResult{}, decErr
		}
		route = decision.Route
		singleDim := decision.SingleDim
		timezoneFallback = decision.TimezoneFallback

		switch route {
		case overviewdomain.RouteSiteTZBitmap:
			err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
				var qErr error
				overviewRes, qErr = uc.repo.QuerySiteTZBitmap(txCtx, scope.WebsiteID, scope.ReportTimezone, effectiveStart, effectiveEnd)
				return qErr
			})
		case overviewdomain.RouteUTCHourlySplice:
			err = database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
				var qErr error
				overviewRes, qErr = uc.repo.QueryUTCHourlySplice(txCtx, scope.WebsiteID, viewerTZ, effectiveStart, effectiveEnd, singleDim)
				return qErr
			})
		default:
			err = database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
				var qErr error
				overviewRes, qErr = uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, viewerTZ, effectiveStart, effectiveEnd, filters)
				return qErr
			})
		}
		if err != nil {
			return overviewdomain.SharedOverviewResult{}, fmt.Errorf("query shared overview (%s): %w", route, err)
		}
	}

	var topPages, countries, regions, cities []overviewdomain.MetricItem
	var visitStats overviewdomain.VisitSummaryStats
	var detailVisitors uint64
	needVisitFallback := route != overviewdomain.RouteSiteTZBitmap ||
		len(filters) > 0 ||
		(overviewRes.Stats.Visits == 0 && (overviewRes.Stats.Pageviews > 0 || overviewRes.Stats.Events > 0))

	if err := database.RunReplicaReadTx(ctx, uc.replicaMgr, func(txCtx context.Context) error {
		var mErr error
		if needVisitFallback {
			visitStats, mErr = uc.repo.QueryVisitSummaryStats(txCtx, scope.WebsiteID, effectiveStart, effectiveEnd, filters)
			if mErr != nil {
				return mErr
			}
		}
		topPages, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "url_path", effectiveStart, effectiveEnd, filters, 10)
		if mErr != nil {
			return mErr
		}
		// 地理分布总览保持全窗基线，便于公开访客在地图与排行卡片上直接切换不同国家或省市。
		countries, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "country", effectiveStart, effectiveEnd, nil, 60)
		if mErr != nil {
			return mErr
		}
		regions, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "region", effectiveStart, effectiveEnd, nil, 80)
		if mErr != nil {
			return mErr
		}
		cities, mErr = uc.repo.QueryMetrics(txCtx, scope.WebsiteID, "city", effectiveStart, effectiveEnd, nil, 80)
		if mErr != nil {
			return mErr
		}
		// 当窗口包含已归档历史时，单独获取现存明细期内的访客基数，防止明细排行占比被全历史总访客稀释失真。
		if coverage.DetailCoverage != "full" && bounds.EarliestEventAt != nil {
			dStart := effectiveStart
			if bounds.EarliestEventAt.After(dStart) {
				dStart = bounds.EarliestEventAt.UTC()
			}
			if effectiveEnd.After(dStart) {
				detailRes, dErr := uc.repo.QueryHypercoreExact(txCtx, scope.WebsiteID, scope.ReportTimezone, dStart, effectiveEnd, filters)
				if dErr == nil {
					detailVisitors = detailRes.Stats.Visitors
				}
			}
		}
		return nil
	}); err != nil {
		return overviewdomain.SharedOverviewResult{}, fmt.Errorf("query shared overview breakdowns: %w", err)
	}

	if needVisitFallback && (visitStats.Visits > 0 || overviewRes.Stats.Visits == 0) {
		overviewRes.Stats.Visits = visitStats.Visits
		overviewRes.Stats.Bounces = visitStats.Bounces
		overviewRes.Stats.TotalDurationSec = visitStats.TotalDurationSec
	}
	applyCoverageMetadata(&overviewRes.Stats, coverage)
	if timezoneFallback {
		overviewRes.Stats.TimezoneFallback = true
	}

	res := overviewdomain.SharedOverviewResult{
		Website:        scope,
		Stats:          overviewRes.Stats,
		Lifetime:       &lifetime,
		Granularity:    overviewRes.Granularity,
		DetailVisitors: detailVisitors,
		Series:         overviewRes.Series,
		Active:         activeCount,
		TopPages:       topPages,
		Countries:      countries,
		Regions:        regions,
		Cities:         cities,
	}
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		wCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_ = cache.SetJSON(wCtx, uc.cacheStore, cacheKey, res, sharedOverviewCacheTTL)
		cancel()
	}
	return res, nil
}

func buildSharedOverviewCacheKey(shareID, viewerTZ string, start, end time.Time, allTime bool, filters []overviewdomain.FilterClause) string {
	parts := make([]string, 0, len(filters)+4)
	if allTime {
		parts = append(parts, viewerTZ, "all_time")
	} else {
		parts = append(parts, viewerTZ, start.UTC().Truncate(time.Minute).Format(time.RFC3339), end.UTC().Truncate(time.Minute).Format(time.RFC3339))
	}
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
