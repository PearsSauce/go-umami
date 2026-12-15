package health

import (
	"go.uber.org/fx"

	healthhttp "umami-go/internal/platform/health/interfaces/http"
	"umami-go/shared/infrastructure/cache"
)

// Module 暴露 platform.health 座装配入口。
var Module = fx.Module("platform.health",
	fx.Provide(func(cacheStore cache.Store) *healthhttp.Handler {
		return healthhttp.NewHandler().WithCacheStore(cacheStore)
	}),
	fx.Invoke((*healthhttp.Handler).RegisterRoutes),
)
