package event

import (
	"context"
	"time"

	"go.uber.org/fx"

	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventgeoip "umami-go/internal/ingest/event/infrastructure/geoip"
	eventratelimit "umami-go/internal/ingest/event/infrastructure/ratelimit"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventhttp "umami-go/internal/ingest/event/interfaces/http"
	eventworker "umami-go/internal/ingest/event/interfaces/worker"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// Module 暴露 ingest.event 座唯一装配出口（规范 §2.3）。
var Module = fx.Module("ingest.event",
	fx.Provide(
		eventrepo.NewEventRepo,
		func(w *eventwal.RingWAL) eventdomain.EventBuffer { return w },
		func(r *eventrepo.EventRepo) eventdomain.EventRepository { return r },
		func(r *eventrepo.EventRepo) eventdomain.WatermarkReader { return r },
		func(r *eventrepo.EventRepo) eventdomain.EventPurger { return r },
		func(lc fx.Lifecycle, env config.EnvConfig) (*eventwal.RingWAL, error) {
			w, err := eventwal.OpenWithOptions(env.IngestWALPath, eventwal.DefaultMaxBytes,
				eventwal.Options{SyncOnAppend: env.IngestWALSyncOnAppend})
			if err != nil {
				return nil, err
			}
			lc.Append(fx.Hook{
				OnStop: func(context.Context) error { return w.Close() },
			})
			return w, nil
		},
		func(
			txMgr database.TransactionManager,
			repo eventdomain.EventRepository,
			lifecycles eventdomain.WebsiteLifecycleReader,
		) *eventcmd.FlushEvents {
			return eventcmd.NewFlushEvents(txMgr, repo).WithWebsiteLifecycleReader(lifecycles)
		},
		func(buf eventdomain.EventBuffer, flushUC *eventcmd.FlushEvents) *eventworker.Flusher {
			return eventworker.NewFlusher(buf, flushUC, 1000, 500*time.Millisecond)
		},
		func(env config.EnvConfig, cacheStore cache.Store) eventdomain.GeoLocator {
			return eventgeoip.NewIPLocationResolver(env.IPLocationURL, env.IPLocationTimeout).WithCacheStore(cacheStore)
		},
		func(src eventdomain.RateLimitSource, cacheStore cache.Store) eventdomain.SiteRateLimiter {
			return eventratelimit.NewTokenBucketLimiter(src).WithCacheStore(cacheStore)
		},
		func(
			websites eventdomain.WebsiteLookup,
			buf eventdomain.EventBuffer,
			geo eventdomain.GeoLocator,
			limiter eventdomain.SiteRateLimiter,
			env config.EnvConfig,
		) *eventhttp.Handler {
			return eventhttp.NewHandler(websites, buf, env.IngestSalt).
				WithGeoLocator(geo).
				WithRateLimiter(limiter)
		},
	),
	fx.Invoke((*eventhttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, flusher *eventworker.Flusher) {
		lc.Append(fx.Hook{
			OnStart: func(context.Context) error {
				flusher.Start()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				return flusher.Stop(ctx)
			},
		})
	}),
)
