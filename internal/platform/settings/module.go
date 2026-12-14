package settings

import (
	"context"

	"go.uber.org/fx"

	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	settingsrepo "umami-go/internal/platform/settings/infrastructure/repository"
	settingshttp "umami-go/internal/platform/settings/interfaces/http"
	"umami-go/shared/infrastructure/config"
)

// Module 暴露 platform.settings 座唯一装配出口：提供动态配置源 config.Source 并周期刷新（规范 §2.3 & §11.2）。
var Module = fx.Module("platform.settings",
	fx.Provide(
		settingsrepo.NewSettingsRepo,
		func(r *settingsrepo.SettingsRepo) settingsdomain.Repository { return r },
		settingscmd.NewSettingsStore,
		func(store *settingscmd.SettingsStore) config.Source[settingsdomain.RuntimeSettings] {
			return store.Source()
		},
		settingshttp.NewHandler,
	),
	fx.Invoke((*settingshttp.Handler).RegisterRoutes),
	fx.Invoke(func(lc fx.Lifecycle, store *settingscmd.SettingsStore) {
		lc.Append(fx.Hook{
			OnStart: func(_ context.Context) error {
				store.Start()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				return store.Stop(ctx)
			},
		})
	}),
)
