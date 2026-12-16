package overview

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// Module 暴露 analytics.overview 座唯一装配出口（规范 §2.3）。
var Module = fx.Module("analytics.overview",
	fx.Provide(
		overviewrepo.NewOverviewRepo,
		func(r *overviewrepo.OverviewRepo) overviewdomain.Repository { return r },
		overviewquery.NewGetOverview,
		overviewquery.NewGetLifetime,
		overviewquery.NewGetActive,
		overviewquery.NewGetMetrics,
		overviewquery.NewListSessions,
		overviewquery.NewListEvents,
		overviewquery.NewGetEventData,
		func(
			txMgr database.TransactionManager,
			replicaMgr database.ReplicaTransactionManager,
			shares overviewdomain.ShareSiteAccessReader,
			repo overviewdomain.Repository,
			cacheStore cache.Store,
		) *overviewquery.GetSharedOverview {
			return overviewquery.NewGetSharedOverview(txMgr, replicaMgr, shares, repo).WithCacheStore(cacheStore)
		},
		func(
			txMgr database.TransactionManager,
			shares overviewdomain.ShareSiteAccessReader,
			repo overviewdomain.Repository,
			cacheStore cache.Store,
		) *overviewquery.GetSharedTotals {
			return overviewquery.NewGetSharedTotals(txMgr, shares, repo).WithCacheStore(cacheStore)
		},
		func(
			overview *overviewquery.GetOverview,
			lifetime *overviewquery.GetLifetime,
			active *overviewquery.GetActive,
			metrics *overviewquery.GetMetrics,
			sessions *overviewquery.ListSessions,
			events *overviewquery.ListEvents,
			eventData *overviewquery.GetEventData,
			sharedOverview *overviewquery.GetSharedOverview,
			sharedTotals *overviewquery.GetSharedTotals,
			authMW echo.MiddlewareFunc,
		) *overviewhttp.Handler {
			return overviewhttp.NewHandler(overview, active, metrics, sessions, events, sharedOverview, authMW).
				WithEventData(eventData).
				WithLifetime(lifetime, sharedTotals)
		},
		func(
			env config.EnvConfig,
			overview *overviewquery.GetOverview,
			active *overviewquery.GetActive,
			metrics *overviewquery.GetMetrics,
			eventData *overviewquery.GetEventData,
			websites overviewdomain.VisibleWebsitesReader,
			authMW echo.MiddlewareFunc,
		) *overviewhttp.CompatHandler {
			return overviewhttp.NewCompatHandler(env.UmamiCompatAPIEnabled, overview, active, metrics, eventData, websites, authMW)
		},
	),
	fx.Invoke((*overviewhttp.Handler).RegisterRoutes),
	fx.Invoke((*overviewhttp.CompatHandler).RegisterRoutes),
)
