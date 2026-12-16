package query

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/database"
)

const sharedTotalsCacheTTL = 30 * time.Second

// GetLifetime 返回指定站点的开站至今永久累计总指标（融合永久归档基线与全部按日精确位图）。
type GetLifetime struct {
	txMgr  database.TransactionManager
	access overviewdomain.WebsiteAccessReader
	repo   overviewdomain.Repository
}

func NewGetLifetime(
	txMgr database.TransactionManager,
	access overviewdomain.WebsiteAccessReader,
	repo overviewdomain.Repository,
) *GetLifetime {
	return &GetLifetime{
		txMgr:  txMgr,
		access: access,
		repo:   repo,
	}
}

func (uc *GetLifetime) Handle(ctx context.Context, principalID, websiteID uuid.UUID) (overviewdomain.SiteLifetimeTotals, error) {
	var scope overviewdomain.WebsiteScope
	var bounds overviewdomain.SiteDataBounds
	var lifetime overviewdomain.SiteLifetimeTotals
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.access.AuthorizeWebsite(txCtx, principalID, websiteID)
		if err != nil {
			return err
		}
		bounds, err = uc.repo.QuerySiteDataBounds(txCtx, scope.WebsiteID)
		if err != nil {
			return err
		}
		_, lifetime, err = uc.repo.QuerySiteLifetime(txCtx, scope.WebsiteID, scope.ReportTimezone, false)
		return err
	}); err != nil {
		return overviewdomain.SiteLifetimeTotals{}, err
	}

	cov := overviewdomain.EvaluateDataCoverage(bounds, scope.ReportTimezone, time.Time{}, time.Time{}, true)
	lifetime.HasArchivedHistory = cov.HasArchivedHistory
	lifetime.DetailAvailableSince = cov.DetailAvailableSince
	if lifetime.FirstDay == "" {
		lifetime.FirstDay = cov.SummarySince
	}
	if lifetime.ArchivedBefore == "" {
		lifetime.ArchivedBefore = cov.ArchivedBefore
	}
	return lifetime, nil
}

// GetSharedTotals 服务 GET /api/share/:slug/totals：
// 严格只读返回公开分享站点的开站累计总 PV / 精确总 UV / 6 项核心总计与当前在线人数，供博客页脚等外部页面跨域轻量读取。
type GetSharedTotals struct {
	txMgr      database.TransactionManager
	shares     overviewdomain.ShareSiteAccessReader
	repo       overviewdomain.Repository
	cacheStore cache.Store
}

func NewGetSharedTotals(
	txMgr database.TransactionManager,
	shares overviewdomain.ShareSiteAccessReader,
	repo overviewdomain.Repository,
) *GetSharedTotals {
	return &GetSharedTotals{
		txMgr:  txMgr,
		shares: shares,
		repo:   repo,
	}
}

func (uc *GetSharedTotals) WithCacheStore(store cache.Store) *GetSharedTotals {
	uc.cacheStore = store
	return uc
}

func (uc *GetSharedTotals) Handle(ctx context.Context, shareID string, now time.Time) (overviewdomain.SharedTotalsResult, error) {
	cleanSlug := strings.TrimSpace(shareID)
	if cleanSlug == "" {
		return overviewdomain.SharedTotalsResult{}, overviewdomain.ErrWebsiteNotFound
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	cacheKey := "share:totals:" + cleanSlug
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		cCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		cached, hit, cErr := cache.GetJSON[overviewdomain.SharedTotalsResult](cCtx, uc.cacheStore, cacheKey)
		cancel()
		if cErr == nil && hit {
			return cached, nil
		}
	}

	var scope overviewdomain.ShareScope
	var bounds overviewdomain.SiteDataBounds
	var lifetime overviewdomain.SiteLifetimeTotals
	var activeCount uint64
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var err error
		scope, err = uc.shares.ResolveByShareID(txCtx, cleanSlug)
		if err != nil {
			return err
		}
		bounds, err = uc.repo.QuerySiteDataBounds(txCtx, scope.WebsiteID)
		if err != nil {
			return err
		}
		_, lifetime, err = uc.repo.QuerySiteLifetime(txCtx, scope.WebsiteID, scope.ReportTimezone, false)
		if err != nil {
			return err
		}
		activeCount, err = uc.repo.QueryActiveVisitors(txCtx, scope.WebsiteID, now.Add(-activeWindowMinutes*time.Minute), now)
		return err
	}); err != nil {
		return overviewdomain.SharedTotalsResult{}, err
	}

	cov := overviewdomain.EvaluateDataCoverage(bounds, scope.ReportTimezone, time.Time{}, time.Time{}, true)
	lifetime.HasArchivedHistory = cov.HasArchivedHistory
	lifetime.DetailAvailableSince = cov.DetailAvailableSince
	if lifetime.FirstDay == "" {
		lifetime.FirstDay = cov.SummarySince
	}
	if lifetime.ArchivedBefore == "" {
		lifetime.ArchivedBefore = cov.ArchivedBefore
	}

	res := overviewdomain.SharedTotalsResult{
		Website:  scope,
		Lifetime: lifetime,
		Active:   activeCount,
	}
	if uc.cacheStore != nil && uc.cacheStore.Enabled() {
		wCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_ = cache.SetJSON(wCtx, uc.cacheStore, cacheKey, res, sharedTotalsCacheTTL)
		cancel()
	}
	return res, nil
}
