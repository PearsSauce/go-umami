package fxapp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"

	securityhttp "umami-go/internal/iam/security/interfaces/http"
	"umami-go/shared/infrastructure/config"
)

func TestTrustedClientIPExtractor(t *testing.T) {
	defaultCIDRs := []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

	t.Run("prefers True-Client-IP behind trusted Docker proxy", func(t *testing.T) {
		e := NewEcho(config.EnvConfig{
			TrustedProxyCIDRs:      defaultCIDRs,
			TrustedClientIPHeaders: []string{"True-Client-IP"},
		})
		var gotIP string
		e.GET("/probe", func(c *echo.Context) error {
			gotIP = c.RealIP()
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "172.29.0.1:41234"
		req.Header.Set("True-Client-IP", "223.104.40.88")
		req.Header.Set("X-Real-IP", "47.100.1.10")
		req.Header.Set("X-Forwarded-For", "1.1.1.1, 223.104.40.88, 47.100.1.10")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if gotIP != "223.104.40.88" {
			t.Fatalf("expected True-Client-IP 223.104.40.88, got %q", gotIP)
		}
	})

	t.Run("rejects spoofed headers from untrusted public peer", func(t *testing.T) {
		e := NewEcho(config.EnvConfig{
			TrustedProxyCIDRs:      defaultCIDRs,
			TrustedClientIPHeaders: []string{"True-Client-IP"},
		})
		var gotIP string
		e.GET("/probe", func(c *echo.Context) error {
			gotIP = c.RealIP()
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "203.0.113.9:51234"
		req.Header.Set("True-Client-IP", "8.8.8.8")
		req.Header.Set("X-Forwarded-For", "9.9.9.9")
		req.Header.Set("X-Real-IP", "1.2.3.4")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if gotIP != "203.0.113.9" {
			t.Fatalf("expected direct peer 203.0.113.9 when untrusted, got %q", gotIP)
		}
	})

	t.Run("falls back to rightmost untrusted XFF then X-Real-IP and unmaps IPv4-in-IPv6", func(t *testing.T) {
		e := NewEcho(config.EnvConfig{
			TrustedProxyCIDRs:      defaultCIDRs,
			TrustedClientIPHeaders: []string{"True-Client-IP"},
		})
		var gotIP string
		e.GET("/probe", func(c *echo.Context) error {
			gotIP = c.RealIP()
			return c.NoContent(http.StatusOK)
		})

		// 1. 无 True-Client-IP 时自右向左跳过内网代理取首个公网 IP（抵抗左侧伪造 8.8.8.8）。
		req1 := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req1.RemoteAddr = "172.29.0.1:41234"
		req1.Header.Set("X-Forwarded-For", "8.8.8.8, 198.51.100.42, 172.29.0.1")
		e.ServeHTTP(httptest.NewRecorder(), req1)
		if gotIP != "198.51.100.42" {
			t.Fatalf("expected rightmost untrusted XFF 198.51.100.42, got %q", gotIP)
		}

		// 2. IPv4-mapped IPv6 自动解包为标准 IPv4。
		req2 := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req2.RemoteAddr = "[::1]:41234"
		req2.Header.Set("True-Client-IP", "::ffff:114.114.114.114")
		e.ServeHTTP(httptest.NewRecorder(), req2)
		if gotIP != "114.114.114.114" {
			t.Fatalf("expected unmapped IPv4 114.114.114.114, got %q", gotIP)
		}

		// 3. 无 True-Client-IP 与 XFF 时回落 X-Real-IP。
		req3 := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req3.RemoteAddr = "127.0.0.1:41234"
		req3.Header.Set("X-Real-IP", "198.51.100.77")
		e.ServeHTTP(httptest.NewRecorder(), req3)
		if gotIP != "198.51.100.77" {
			t.Fatalf("expected X-Real-IP 198.51.100.77, got %q", gotIP)
		}
	})

	t.Run("isolates auth throttle buckets by True-Client-IP behind shared Docker bridge", func(t *testing.T) {
		e := NewEcho(config.EnvConfig{
			TrustedProxyCIDRs:      defaultCIDRs,
			TrustedClientIPHeaders: []string{"True-Client-IP"},
		})
		throttle := securityhttp.NewAuthThrottle(1, 0.001)
		e.Use(throttle.Middleware())
		e.POST("/v1/iam/authn/me/login", func(c *echo.Context) error {
			return c.NoContent(http.StatusOK)
		})

		call := func(clientIP string) int {
			req := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/login", nil)
			req.RemoteAddr = "172.29.0.1:50000"
			req.Header.Set("True-Client-IP", clientIP)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			return rec.Code
		}

		if code := call("198.51.100.1"); code != http.StatusOK {
			t.Fatalf("first call for user A expected 200, got %d", code)
		}
		if code := call("198.51.100.1"); code != http.StatusTooManyRequests {
			t.Fatalf("second call for user A expected 429, got %d", code)
		}
		// 同一反代网桥下不同 True-Client-IP 享有独立限流桶，不被误伤。
		if code := call("198.51.100.2"); code != http.StatusOK {
			t.Fatalf("first call for user B expected 200, got %d", code)
		}
	})

	t.Run("ignores proxy headers when TrustedProxyDisabled is true", func(t *testing.T) {
		e := NewEcho(config.EnvConfig{
			TrustedProxyDisabled:   true,
			TrustedClientIPHeaders: []string{"True-Client-IP"},
		})
		var gotIP string
		e.GET("/probe", func(c *echo.Context) error {
			gotIP = c.RealIP()
			return c.NoContent(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "127.0.0.1:41234"
		req.Header.Set("True-Client-IP", "223.104.40.88")
		e.ServeHTTP(httptest.NewRecorder(), req)
		if gotIP != "127.0.0.1" {
			t.Fatalf("expected direct peer 127.0.0.1 when proxy trust disabled, got %q", gotIP)
		}
	})
}
