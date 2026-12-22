package link

import (
	"context"

	"go.uber.org/fx"

	linkcmd "umami-go/internal/workspace/link/application/command"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkhttp "umami-go/internal/workspace/link/interfaces/http"
	linkworker "umami-go/internal/workspace/link/interfaces/worker"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// Module 是 workspace.link 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("workspace.link",
	fx.Provide(
		linkrepo.NewLinkRepo,
		func(r *linkrepo.LinkRepo) linkdomain.Repository { return r },
		func(r *linkrepo.LinkRepo) linkdomain.LinkHitPurger { return r },
		linkcmd.NewFlushLinkHits,
		func(flush *linkcmd.FlushLinkHits, env config.EnvConfig) (*linkworker.HitSpool, error) {
			return linkworker.OpenHitSpool(flush, 0, env.SpoolDir, env.LinkHitsSpoolCapacity)
		},
		func(s *linkworker.HitSpool) linkdomain.HitRecorder { return s },
		func(
			tx database.TransactionManager,
			perms linkdomain.WebsitePermissionReader,
			repo linkdomain.Repository,
			cacheStore cache.Store,
			recorder linkdomain.HitRecorder,
		) *linkcmd.ManageLinks {
			return linkcmd.NewManageLinks(tx, perms, repo).
				WithCacheStore(cacheStore).
				WithHitRecorder(recorder)
		},
		linkquery.NewListLinks,
		linkhttp.NewHandler,
	),
	fx.Invoke((*linkhttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, spool *linkworker.HitSpool) {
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
