package fxapp

import (
	"net/http"
	"strings"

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

// publicIngestCORSPaths 定义无凭据公开采集面路由集合：允许任意被统计站点跨域上报并暴露 x-umami-cache，
// 与带 AllowCredentials 的控制台 /v1/* CORS 白名单严格隔离，防止被统计站点获得控制台凭据访问面。
var publicIngestCORSPaths = map[string]bool{
	"/api/send":   true,
	"/api/batch":  true,
	"/api/vitals": true,
	"/api/error":  true,
}

func isPublicIngestCORSPath(reqPath string) bool {
	return publicIngestCORSPaths[reqPath]
}

// isPublicStaticCORSPath 标识内置公开无凭据静态构建资产（/assets/* 与 /script.js）。
// 该类路由由 webembed 自行输出 Access-Control-Allow-Origin: *，必须跳过控制台带凭据 CORS 中间件，
// 防止同源访问时同时出现 ACAO=* 与 Allow-Credentials=true 导致浏览器拒绝加载，或非白名单 Origin 缺失 ACAO。
func isPublicStaticCORSPath(reqPath string) bool {
	return reqPath == "/script.js" || strings.HasPrefix(reqPath, "/assets/")
}

// publicIngestCORSMiddleware 为公开匿名采集面提供无凭据跨域放行与预检缓存（24h），
// 确保任意子域或第三方站点引入 script.js 后无需重启修改 CORS_ALLOWED_ORIGINS 即可上报。
func publicIngestCORSMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if !isPublicIngestCORSPath(c.Request().URL.Path) {
				return next(c)
			}
			hdr := c.Response().Header()
			hdr.Set(echo.HeaderAccessControlAllowOrigin, "*")
			hdr.Set(echo.HeaderAccessControlAllowMethods, "POST, OPTIONS")
			hdr.Set(echo.HeaderAccessControlAllowHeaders, "Content-Type, Accept, x-umami-cache")
			hdr.Set(echo.HeaderAccessControlExposeHeaders, "x-umami-cache")
			hdr.Set(echo.HeaderAccessControlMaxAge, "86400")
			if c.Request().Method == http.MethodOptions {
				return c.NoContent(http.StatusNoContent)
			}
			return next(c)
		}
	}
}

// NewEcho 创建符合控制台 2 MiB 全局请求体上限、RequestID 与双访问面隔离 CORS 配置的 Echo v5 实例。
func NewEcho(env config.EnvConfig) *echo.Echo {
	e := echo.New()
	e.Use(middleware.RequestID())
	e.Use(middleware.Recover())
	e.Use(middleware.BodyLimit(2 << 20))
	e.Use(publicIngestCORSMiddleware())
	if len(env.CORSAllowedOrigins) > 0 {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			Skipper: func(c *echo.Context) bool {
				p := c.Request().URL.Path
				return isPublicIngestCORSPath(p) || isPublicStaticCORSPath(p)
			},
			AllowOrigins:     env.CORSAllowedOrigins,
			AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
			AllowHeaders:     corsAllowHeaders,
			ExposeHeaders:    []string{echo.HeaderXRequestID},
			AllowCredentials: true,
		}))
	}
	return e
}
