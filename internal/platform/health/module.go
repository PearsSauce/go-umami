package health

import (
	"go.uber.org/fx"

	healthdomain "umami-go/internal/platform/health/domain"
	healthhttp "umami-go/internal/platform/health/interfaces/http"
	"umami-go/shared/infrastructure/cache"
)

// Module 暴露 platform.health 座装配入口。
var Module = fx.Module("platform.health",
	fx.Provide(
		func(dbPinger healthdomain.DatabasePinger, cacheStore cache.Store) *healthhttp.Handler {
			return healthhttp.NewHandler().
				WithDatabasePinger(dbPinger).
				WithCacheStore(cacheStore)
		},
		func(h *healthhttp.Handler) healthdomain.DrainStateController { return h },
	),
	fx.Invoke((*healthhttp.Handler).RegisterRoutes),
)
