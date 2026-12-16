package fxapp

import (
	"net"
	"net/http"
	"net/netip"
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
	"MCP-Protocol-Version",
	"Mcp-Session-Id",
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

// isPublicShareTotalsCORSPath 标识无凭据公开总 PV/UV 只读挂件端点（/api/share/:slug/totals）。
// 允许任意外部博客与静态站跨域只读拉取累计访问量，与带凭据的控制台 /v1/* 严格隔离。
func isPublicShareTotalsCORSPath(reqPath string) bool {
	return strings.HasPrefix(reqPath, "/api/share/") && strings.HasSuffix(reqPath, "/totals")
}

// publicIngestCORSMiddleware 为公开匿名采集面及公开只读总计端点提供无凭据跨域放行与预检缓存（24h），
// 确保任意子域或第三方站点引入 script.js 或页脚总计挂件后无需重启修改 CORS_ALLOWED_ORIGINS。
func publicIngestCORSMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			p := c.Request().URL.Path
			if isPublicShareTotalsCORSPath(p) {
				hdr := c.Response().Header()
				hdr.Set(echo.HeaderAccessControlAllowOrigin, "*")
				hdr.Set(echo.HeaderAccessControlAllowMethods, "GET, OPTIONS")
				hdr.Set(echo.HeaderAccessControlAllowHeaders, "Accept")
				hdr.Set(echo.HeaderAccessControlMaxAge, "86400")
				if c.Request().Method == http.MethodOptions {
					return c.NoContent(http.StatusNoContent)
				}
				return next(c)
			}
			if !isPublicIngestCORSPath(p) {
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

// parseTrustedProxyPrefixes 将部署期配置的 CIDR 或单 IP 清单解析为 netip.Prefix 集合；非法条目静默跳过。
func parseTrustedProxyPrefixes(raw []string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if p, err := netip.ParsePrefix(trimmed); err == nil {
			prefixes = append(prefixes, p)
			continue
		}
		if addr, err := netip.ParseAddr(trimmed); err == nil {
			unmapped := addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(unmapped, unmapped.BitLen()))
		}
	}
	return prefixes
}

func isTrustedProxyAddr(addr netip.Addr, prefixes []netip.Prefix) bool {
	if !addr.IsValid() || len(prefixes) == 0 {
		return false
	}
	unmapped := addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(unmapped) {
			return true
		}
	}
	return false
}

func parseIPCandidate(raw string) (netip.Addr, bool) {
	cand := strings.TrimSpace(raw)
	if cand == "" {
		return netip.Addr{}, false
	}
	if host, _, err := net.SplitHostPort(cand); err == nil {
		cand = host
	}
	cand = strings.Trim(cand, "[]")
	addr, err := netip.ParseAddr(cand)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// newClientIPExtractor 构造防伪造的客户端真实 IP 提取器：
// 1. 仅当直连对端（RemoteAddr）命中 TrustedProxyCIDRs 时才采信反代头，公网直连一律返回对端 IP；
// 2. 命中可信代理后优先读取显式配置的 TrustedClientIPHeaders（如阿里云 ESA 的 True-Client-IP）；
// 3. 否则自右向左扫描 X-Forwarded-For 取首个非可信代理 IP（防止客户端伪造左侧 XFF 绕过限流），
//    再回落至 X-Real-IP 与直连对端 IP。
func newClientIPExtractor(env config.EnvConfig) echo.IPExtractor {
	var trustedPrefixes []netip.Prefix
	if !env.TrustedProxyDisabled {
		cidrs := env.TrustedProxyCIDRs
		if len(cidrs) == 0 {
			cidrs = config.DefaultTrustedProxyCIDRs()
		}
		trustedPrefixes = parseTrustedProxyPrefixes(cidrs)
	}
	priorityHeaders := make([]string, 0, len(env.TrustedClientIPHeaders))
	for _, h := range env.TrustedClientIPHeaders {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			priorityHeaders = append(priorityHeaders, trimmed)
		}
	}
	return func(req *http.Request) string {
		if req == nil {
			return ""
		}
		peerAddr, peerOK := parseIPCandidate(req.RemoteAddr)
		if !peerOK {
			return strings.TrimSpace(req.RemoteAddr)
		}
		if !isTrustedProxyAddr(peerAddr, trustedPrefixes) {
			return peerAddr.String()
		}

		for _, headerName := range priorityHeaders {
			val := strings.TrimSpace(req.Header.Get(headerName))
			if val == "" {
				continue
			}
			for _, part := range strings.Split(val, ",") {
				if addr, ok := parseIPCandidate(part); ok {
					return addr.String()
				}
			}
		}

		if xff := strings.TrimSpace(req.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			var leftmostValid netip.Addr
			for i := len(parts) - 1; i >= 0; i-- {
				addr, ok := parseIPCandidate(parts[i])
				if !ok {
					continue
				}
				leftmostValid = addr
				if !isTrustedProxyAddr(addr, trustedPrefixes) {
					return addr.String()
				}
			}
			if leftmostValid.IsValid() {
				return leftmostValid.String()
			}
		}

		if xri := strings.TrimSpace(req.Header.Get("X-Real-IP")); xri != "" {
			if addr, ok := parseIPCandidate(xri); ok {
				return addr.String()
			}
		}

		return peerAddr.String()
	}
}

// NewEcho 创建符合控制台 2 MiB 全局请求体上限、可信代理真实 IP 提取、RequestID 与双访问面隔离 CORS 配置的 Echo v5 实例。
func NewEcho(env config.EnvConfig) *echo.Echo {
	e := echo.New()
	e.IPExtractor = newClientIPExtractor(env)
	e.Use(middleware.RequestID())
	e.Use(middleware.Recover())
	e.Use(middleware.BodyLimit(2 << 20))
	e.Use(publicIngestCORSMiddleware())
	if len(env.CORSAllowedOrigins) > 0 {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			Skipper: func(c *echo.Context) bool {
				p := c.Request().URL.Path
				return isPublicIngestCORSPath(p) || isPublicStaticCORSPath(p) || isPublicShareTotalsCORSPath(p)
			},
			AllowOrigins:     env.CORSAllowedOrigins,
			AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
			AllowHeaders:     corsAllowHeaders,
			ExposeHeaders:    []string{echo.HeaderXRequestID, "Mcp-Session-Id"},
			AllowCredentials: true,
		}))
	}
	return e
}
