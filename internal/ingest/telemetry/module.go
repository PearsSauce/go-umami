package telemetry

import (
	"context"

	"go.uber.org/fx"

	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	teleratelimit "umami-go/internal/ingest/telemetry/infrastructure/ratelimit"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	telehttp "umami-go/internal/ingest/telemetry/interfaces/http"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

// Module 是 ingest.telemetry 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("ingest.telemetry",
	fx.Provide(
		telerepo.NewTelemetryRepo,
		func(r *telerepo.TelemetryRepo) teledomain.Repository { return r },
		func(r *telerepo.TelemetryRepo) teledomain.TelemetryPurger { return r },
		func(cacheStore cache.Store) teledomain.ErrorRateLimiter {
			return teleratelimit.NewRedisErrorLimiter(cacheStore, 20, 60)
		},
		telecmd.NewFlushTelemetry,
		func(flush *telecmd.FlushTelemetry, env config.EnvConfig) (*teleworker.Spool, error) {
			return teleworker.OpenSpool(flush, 0, env.SpoolDir, env.TelemetrySpoolCapacity)
		},
		func(sites teledomain.WebsiteLookup, limiter teledomain.ErrorRateLimiter, spool *teleworker.Spool, env config.EnvConfig) *telehttp.Handler {
			return telehttp.NewHandler(sites, limiter, spool).WithSalt(env.IngestSalt)
		},
	),
	fx.Invoke((*telehttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, spool *teleworker.Spool) {
		lc.Append(fx.Hook{
			OnStart: func(_ context.Context) error {
				spool.Start()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				return spool.Stop(ctx)
			},
		})
	}),
)
