package http

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"

	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/http/response"
)

// authSurfacePrefixes 显式列举全部接受凭据且不要求已登录的公开认证面端点前缀（规范 §7.5）。
// 任何新增公开验凭据路由必须在同一次提交登记于此，由 cmd/routecheck 在构建期强制核对。
// 明确不纳入此名单的三类：登出（logout）、已登录态轮询、公开数据采集泳道（由采集限流器独立治理）。
var authSurfacePrefixes = []string{
	"/v1/iam/authn/me/login",
	"/v1/iam/authn/me/register",
	"/v1/iam/authn/me/refresh",
	"/v1/iam/authn/me/oidc/start",
	"/v1/iam/authn/me/oidc/callback",
	"/v1/iam/authn/me/oidc/backchannel-logout",
	"/v1/iam/security/me/2fa/verify",
	"/v1/workspace/website/public/share-auth",
}

// AuthSurfacePrefixes 返回认证面限流前缀副本，供中间件与构建期自检读取。
func AuthSurfacePrefixes() []string {
	out := make([]string, len(authSurfacePrefixes))
	copy(out, authSurfacePrefixes)
	return out
}

// IsAuthSurfacePath 判断给定请求路径是否落入认证面限流覆盖范围。
func IsAuthSurfacePath(path string) bool {
	for _, prefix := range authSurfacePrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// AuthThrottle 对命中 authSurfacePrefixes 的请求按来源 IP 执行内存/Redis 令牌桶限流。
// 超限固定返回 429 + RATE_LIMITED，与"凭据错误"和"账号锁定"保持三条独立文案（通则 §6.6）。
type AuthThrottle struct {
	store    cache.Store
	mu       sync.Mutex
	buckets  map[string]*bucket
	capacity float64
	refillPS float64
	nowFn    func() time.Time
}

// NewAuthThrottle 构造认证面限流器（默认单 IP 每分钟 20 次、突发容量 10）。
func NewAuthThrottle(capacity float64, refillPerSecond float64) *AuthThrottle {
	if capacity <= 0 {
		capacity = 10
	}
	if refillPerSecond <= 0 {
		refillPerSecond = 20.0 / 60.0
	}
	return &AuthThrottle{
		buckets:  make(map[string]*bucket),
		capacity: capacity,
		refillPS: refillPerSecond,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
}

// WithCacheStore 挂载共享 Redis 缓存层，在多实例部署下统一认证面防爆破配额；异常时自动回落本地内存。
func (t *AuthThrottle) WithCacheStore(store cache.Store) *AuthThrottle {
	t.store = store
	return t
}

func (t *AuthThrottle) Allow(key string) bool {
	now := t.nowFn()
	if t.store != nil && t.store.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		allowed, _, err := t.store.AllowTokenBucket(ctx, "rl:auth:"+key, t.capacity, t.refillPS, 1, now)
		cancel()
		if err == nil {
			return allowed
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.buckets) > 10000 {
		cutoff := now.Add(-10 * time.Minute)
		for k, b := range t.buckets {
			if b.lastSeen.Before(cutoff) {
				delete(t.buckets, k)
			}
		}
	}

	b, ok := t.buckets[key]
	if !ok {
		t.buckets[key] = &bucket{tokens: t.capacity - 1, lastSeen: now}
		return true
	}
	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * t.refillPS
		if b.tokens > t.capacity {
			b.tokens = t.capacity
		}
		b.lastSeen = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Middleware 注册为全局前置中间件，仅拦截显式命中 authSurfacePrefixes 的公开验凭据路径。
func (t *AuthThrottle) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			path := c.Request().URL.Path
			if !IsAuthSurfacePath(path) {
				return next(c)
			}
			key := c.RealIP() + "|" + path
			if !t.Allow(key) {
				return response.FailErr(c, apperr.New(apperr.CodeRateLimited, nil))
			}
			return next(c)
		}
	}
}
