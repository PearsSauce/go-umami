package overview

import (
	"go.uber.org/fx"

	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
)

// Module 暴露 analytics.overview 座唯一装配出口（规范 §2.3）。
var Module = fx.Module("analytics.overview",
	fx.Provide(
		overviewrepo.NewOverviewRepo,
		func(r *overviewrepo.OverviewRepo) overviewdomain.Repository { return r },
		overviewquery.NewGetOverview,
		overviewquery.NewGetActive,
		overviewquery.NewGetMetrics,
		overviewquery.NewListSessions,
		overviewquery.NewListEvents,
		overviewquery.NewGetSharedOverview,
		overviewhttp.NewHandler,
	),
	fx.Invoke((*overviewhttp.Handler).RegisterRoutes),
)
