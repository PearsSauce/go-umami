package telemetry

import (
	"context"
	"time"

	"go.uber.org/fx"

	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	telehttp "umami-go/internal/ingest/telemetry/interfaces/http"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
)

// Module 是 ingest.telemetry 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("ingest.telemetry",
	fx.Provide(
		telerepo.NewTelemetryRepo,
		func(r *telerepo.TelemetryRepo) teledomain.Repository { return r },
		func(r *telerepo.TelemetryRepo) teledomain.TelemetryPurger { return r },
		func() *teledomain.TokenBucketLimiter {
			return teledomain.NewTokenBucketLimiter(20, 60)
		},
		telecmd.NewFlushTelemetry,
		func(flush *telecmd.FlushTelemetry) *teleworker.Spool {
			return teleworker.NewSpool(flush, 400*time.Millisecond)
		},
		telehttp.NewHandler,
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
