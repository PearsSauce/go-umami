package health

import (
	"go.uber.org/fx"

	healthhttp "umami-go/internal/platform/health/interfaces/http"
)

// Module 暴露 platform.health 座装配入口。
var Module = fx.Module("platform.health",
	fx.Provide(healthhttp.NewHandler),
	fx.Invoke((*healthhttp.Handler).RegisterRoutes),
)
