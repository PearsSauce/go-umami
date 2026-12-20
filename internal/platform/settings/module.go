package settings

import (
	"context"
	"time"

	"go.uber.org/fx"

	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	settingsrepo "umami-go/internal/platform/settings/infrastructure/repository"
	settingshttp "umami-go/internal/platform/settings/interfaces/http"
	settingsworker "umami-go/internal/platform/settings/interfaces/worker"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// Module 暴露 platform.settings 座唯一装配出口：提供动态配置源 config.Source 并周期刷新（规范 §2.3 & §11.2）。
var Module = fx.Module("platform.settings",
	fx.Provide(
		settingsrepo.NewSettingsRepo,
		func(r *settingsrepo.SettingsRepo) settingsdomain.Repository { return r },
		func(
			tx database.TransactionManager,
			repo settingsdomain.Repository,
			stepUp settingsdomain.StepUpVerifier,
			purger settingsdomain.RetentionPurger,
		) *settingscmd.SettingsStore {
			return settingscmd.NewSettingsStore(tx, repo, stepUp).WithRetentionPurger(purger)
		},
		func(store *settingscmd.SettingsStore) config.Source[settingsdomain.RuntimeSettings] {
			return store.Source()
		},
		func(
			src config.Source[settingsdomain.RuntimeSettings],
			purger settingsdomain.RetentionPurger,
		) *settingsworker.RetentionGCWorker {
			return settingsworker.NewRetentionGCWorker(src, purger, 2*time.Minute, 6*time.Hour)
		},
		settingshttp.NewHandler,
	),
	fx.Invoke((*settingshttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, store *settingscmd.SettingsStore, gcWorker *settingsworker.RetentionGCWorker) {
		lc.Append(fx.Hook{
			OnStart: func(_ context.Context) error {
				store.Start()
				gcWorker.Start()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				gcErr := gcWorker.Stop(ctx)
				storeErr := store.Stop(ctx)
				if gcErr != nil {
					return gcErr
				}
				return storeErr
			},
		})
	}),
)
