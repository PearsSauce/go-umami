package health

import (
	"context"

	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	"umami-go/internal/platform/health/application/query"
	healthdomain "umami-go/internal/platform/health/domain"
	"umami-go/internal/platform/health/infrastructure/repository"
	healthhttp "umami-go/internal/platform/health/interfaces/http"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

// Module 暴露 platform.health 座装配入口。
var Module = fx.Module("platform.health",
	fx.Provide(
		func() healthdomain.RuntimeRepository { return &repository.Runtime{} },
		query.NewMonitor,
		func(m *query.Monitor, authMW echo.MiddlewareFunc, env config.EnvConfig) *healthhttp.RuntimeHandler {
			return healthhttp.NewRuntimeHandler(m, authMW, env)
		},
		func(dbPinger healthdomain.DatabasePinger, cacheStore cache.Store) *healthhttp.Handler {
			return healthhttp.NewHandler().
				WithDatabasePinger(dbPinger).
				WithCacheStore(cacheStore)
		},
		func(h *healthhttp.Handler) healthdomain.DrainStateController { return h },
	),
	fx.Invoke((*healthhttp.Handler).RegisterRoutes),
	fx.Invoke((*healthhttp.RuntimeHandler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, m *query.Monitor) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		lc.Append(fx.Hook{
			OnStart: func(context.Context) error { go func() { defer close(done); m.Run(ctx) }(); return nil },
			OnStop: func(stop context.Context) error {
				cancel()
				select {
				case <-done:
					return nil
				case <-stop.Done():
					return stop.Err()
				}
			},
		})
	}),
)
