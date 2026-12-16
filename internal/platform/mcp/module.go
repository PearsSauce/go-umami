package mcp

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	mcpquery "umami-go/internal/platform/mcp/application/query"
	mcprl "umami-go/internal/platform/mcp/infrastructure/ratelimit"
	mcphttp "umami-go/internal/platform/mcp/interfaces/http"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

// Module 装配 platform.mcp 座，为座内唯一允许引用 fx 的文件（通则 §1.4）。
var Module = fx.Module("platform.mcp",
	fx.Provide(
		mcpquery.NewOperationsService,
		func(store cache.Store, env config.EnvConfig) *mcprl.Limiter {
			return mcprl.NewLimiter(store, env.MCPRateLimitPerMin)
		},
		func(env config.EnvConfig, authMW echo.MiddlewareFunc, ops *mcpquery.OperationsService, limiter *mcprl.Limiter) *mcphttp.Handler {
			return mcphttp.NewHandler(env.MCPEnabled, authMW, ops, limiter)
		},
	),
	fx.Invoke(func(e *echo.Echo, h *mcphttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
