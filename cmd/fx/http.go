package fxapp

import (
	"net/http"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"umami-go/shared/infrastructure/config"
)

// corsAllowHeaders 是全仓自定义请求头允许清单（规范 §7.4）。
// 新增任何自定义请求头必须同步登记于此，否则浏览器预检将报跨域且服务端无日志。
var corsAllowHeaders = []string{
	echo.HeaderOrigin,
	echo.HeaderContentType,
	echo.HeaderAccept,
	echo.HeaderAuthorization,
	echo.HeaderXRequestID,
	"X-Umami-Confirm",
	"X-Umami-Step-Up",
	"x-umami-cache",
}

// NewEcho 创建符合控制台 2 MiB 全局请求体上限、RequestID 与统一 CORS 配置的 Echo v5 实例。
func NewEcho(env config.EnvConfig) *echo.Echo {
	e := echo.New()
	e.Use(middleware.RequestID())
	e.Use(middleware.Recover())
	e.Use(middleware.BodyLimit(2 << 20))
	if len(env.CORSAllowedOrigins) > 0 {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			AllowOrigins:     env.CORSAllowedOrigins,
			AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
			AllowHeaders:     corsAllowHeaders,
			AllowCredentials: true,
		}))
	}
	return e
}
