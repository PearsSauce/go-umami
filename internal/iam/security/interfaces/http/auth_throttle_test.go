package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/labstack/echo/v5"

	"umami-go/shared/infrastructure/cache"
)

func TestAuthThrottleLimitsOnlyAuthSurfaceAndReturns429(t *testing.T) {
	e := echo.New()
	throttle := NewAuthThrottle(2, 0.001)
	e.Use(throttle.Middleware())
	e.POST("/v1/iam/authn/me/login", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	e.POST("/v1/iam/authn/me/logout", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})

	// 登录端点第 1、2 次放行，第 3 次触发 429 RATE_LIMITED。
	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/login", nil)
		req.RemoteAddr = "203.0.113.10:12345"
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		want := http.StatusOK
		if i == 3 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("login attempt %d: got status %d, want %d", i, rec.Code, want)
		}
	}

	// 登出端点明确不在认证面名单内，不受限流影响。
	for i := 1; i <= 4; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/logout", nil)
		req.RemoteAddr = "203.0.113.10:12345"
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("logout attempt %d should not be throttled, got %d", i, rec.Code)
		}
	}
}

func TestAuthThrottle_RedisSharedAcrossInstances(t *testing.T) {
	mr := miniredis.RunT(t)
	store, err := cache.NewRedisStore("redis://"+mr.Addr()+"/0", "umami-auth")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	nodeA := NewAuthThrottle(2, 0.001).WithCacheStore(store)
	nodeB := NewAuthThrottle(2, 0.001).WithCacheStore(store)

	key := "203.0.113.50|/v1/iam/authn/me/login"
	if !nodeA.Allow(key) {
		t.Fatalf("attempt 1 on nodeA expected allowed")
	}
	if !nodeB.Allow(key) {
		t.Fatalf("attempt 2 on nodeB expected allowed")
	}
	if nodeA.Allow(key) {
		t.Fatalf("attempt 3 on nodeA expected denied by shared redis bucket")
	}
}
