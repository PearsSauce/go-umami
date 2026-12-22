package vitals

import (
	"context"

	"go.uber.org/fx"

	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsratelimit "umami-go/internal/ingest/vitals/infrastructure/ratelimit"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	vitalshttp "umami-go/internal/ingest/vitals/interfaces/http"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

// Module 是 ingest.vitals 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("ingest.vitals",
	fx.Provide(
		vitalsrepo.NewVitalsRepo,
		func(r *vitalsrepo.VitalsRepo) vitalsdomain.Repository { return r },
		func(r *vitalsrepo.VitalsRepo) vitalsdomain.VitalsPurger { return r },
		func(cacheStore cache.Store) vitalsdomain.VitalsRateLimiter {
			return vitalsratelimit.NewVitalsLimiter(cacheStore, 50, 150)
		},
		vitalscmd.NewFlushVitals,
		func(flush *vitalscmd.FlushVitals, env config.EnvConfig) (*vitalsworker.Spool, error) {
			return vitalsworker.OpenSpool(flush, 0, env.SpoolDir, env.VitalsSpoolCapacity)
		},
		func(
			sites vitalsdomain.WebsiteLookup,
			limiter vitalsdomain.VitalsRateLimiter,
			spool *vitalsworker.Spool,
			env config.EnvConfig,
		) *vitalshttp.Handler {
			return vitalshttp.NewHandler(sites, spool).
				WithRateLimiter(limiter).
				WithSalt(env.IngestSalt)
		},
	),
	fx.Invoke((*vitalshttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, spool *vitalsworker.Spool) {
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
