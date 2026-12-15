package rollup

import (
	"context"
	"time"

	"go.uber.org/fx"

	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rollupdomain "umami-go/internal/analytics/rollup/domain"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
)

// Module 暴露 analytics.rollup 座唯一装配入口（规范 §2.3）。
var Module = fx.Module("analytics.rollup",
	fx.Provide(
		rolluprepo.NewRollupRepo,
		func(r *rolluprepo.RollupRepo) rollupdomain.Repository { return r },
		func(r *rolluprepo.RollupRepo) rollupdomain.RollupPurger { return r },
		rollupcmd.NewAdvanceWatermarks,
		func(uc *rollupcmd.AdvanceWatermarks) *rollupworker.Runner {
			return rollupworker.NewRunner(uc, 2*time.Second, 50)
		},
	),
	fx.Invoke(func(lc fx.Lifecycle, runner *rollupworker.Runner) {
		ctx, cancel := context.WithCancel(context.Background())
		lc.Append(fx.Hook{
			OnStart: func(context.Context) error {
				go runner.Run(ctx)
				return nil
			},
			OnStop: func(context.Context) error {
				cancel()
				return nil
			},
		})
	}),
)
