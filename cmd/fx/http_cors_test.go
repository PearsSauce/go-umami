package fxapp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"umami-go/shared/infrastructure/config"
)

func TestDualSurfaceCORSIsolation(t *testing.T) {
	e := NewEcho(config.EnvConfig{
		CORSAllowedOrigins: []string{"https://tj.tqq.me"},
	})
	e.POST("/api/send", func(c *echo.Context) error {
		c.Response().Header().Set("x-umami-cache", "sess-cache-token-1")
		return c.NoContent(http.StatusAccepted)
	})
	e.POST("/api/batch", func(c *echo.Context) error {
		return c.NoContent(http.StatusAccepted)
	})
	e.POST("/api/vitals", func(c *echo.Context) error {
		return c.NoContent(http.StatusAccepted)
	})
	e.POST("/api/error", func(c *echo.Context) error {
		return c.NoContent(http.StatusAccepted)
	})
	e.GET("/v1/iam/user/me", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	})

	// 1. 跨子域/第三方站点对全部 4 条公开采集路径的 OPTIONS 预检必须放行 *、暴露 x-umami-cache 且绝不带 Allow-Credentials。
	for _, path := range []string{"/api/send", "/api/batch", "/api/vitals", "/api/error"} {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", "https://www.tqq.me")
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type, x-umami-cache")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s OPTIONS: expected 204, got %d", path, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("%s OPTIONS: expected ACAO=*, got %q", path, got)
		}
		if got := rec.Header().Get("Access-Control-Expose-Headers"); !strings.Contains(got, "x-umami-cache") {
			t.Fatalf("%s OPTIONS: expected x-umami-cache exposed, got %q", path, got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
			t.Fatalf("%s OPTIONS: public ingest must never set Allow-Credentials, got %q", path, got)
		}
		if got := rec.Header().Get("Access-Control-Max-Age"); got != "86400" {
			t.Fatalf("%s OPTIONS: expected Max-Age=86400, got %q", path, got)
		}
	}

	// 2. 真实 POST /api/send 响应同样必须携带 ACAO=* 与 Expose-Headers: x-umami-cache。
	postReq := httptest.NewRequest(http.MethodPost, "/api/send", strings.NewReader(`{"type":"event"}`))
	postReq.Header.Set("Origin", "https://www.tqq.me")
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	e.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/send: expected 202, got %d", postRec.Code)
	}
	if postRec.Header().Get("Access-Control-Allow-Origin") != "*" ||
		postRec.Header().Get("Access-Control-Expose-Headers") != "x-umami-cache" ||
		postRec.Header().Get("x-umami-cache") != "sess-cache-token-1" {
		t.Fatalf("POST /api/send: unexpected CORS headers: %+v", postRec.Header())
	}

	// 3. 控制台 /v1/* 必须严格遵守 CORS_ALLOWED_ORIGINS：拒绝未授权来源（如 www.tqq.me），放行受控来源（tj.tqq.me 且带凭据）。
	blockedReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	blockedReq.Header.Set("Origin", "https://www.tqq.me")
	blockedRec := httptest.NewRecorder()
	e.ServeHTTP(blockedRec, blockedReq)
	if got := blockedRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("console /v1/* must not allow unlisted origin www.tqq.me, got ACAO=%q", got)
	}

	allowedReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	allowedReq.Header.Set("Origin", "https://tj.tqq.me")
	allowedRec := httptest.NewRecorder()
	e.ServeHTTP(allowedRec, allowedReq)
	if got := allowedRec.Header().Get("Access-Control-Allow-Origin"); got != "https://tj.tqq.me" {
		t.Fatalf("console /v1/* should allow listed origin tj.tqq.me, got ACAO=%q", got)
	}
	if got := allowedRec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("console /v1/* should set Allow-Credentials=true for listed origin, got %q", got)
	}
}

func TestPublicIngestCORSWorksEvenWhenGlobalCORSOriginsEmpty(t *testing.T) {
	e := NewEcho(config.EnvConfig{})
	req := httptest.NewRequest(http.MethodOptions, "/api/send", nil)
	req.Header.Set("Origin", "https://blog.example.org")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("expected open public ingest CORS with empty CORS_ALLOWED_ORIGINS, got code=%d acao=%q",
			rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestPublicStaticAssetsSkipCredentialedConsoleCORS(t *testing.T) {
	e := NewEcho(config.EnvConfig{
		CORSAllowedOrigins: []string{"https://tj.tqq.me"},
	})
	serveStatic := func(c *echo.Context) error {
		c.Response().Header().Set("Access-Control-Allow-Origin", "*")
		return c.String(http.StatusOK, "export default 1;")
	}
	e.GET("/assets/*", serveStatic)
	e.GET("/script.js", serveStatic)
	e.GET("/v1/iam/user/me", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	})

	// QQ iOS WKWebView 跨协议（http:// -> https://）或 Origin: null 及同源 https:// 加载模块脚本时，
	// 均必须得到合法的无凭据 ACAO=*，绝不可混入 Allow-Credentials: true。
	for _, path := range []string{"/assets/LoginPage-test.js", "/script.js"} {
		for _, origin := range []string{"http://tj.tqq.me", "null", "https://tj.tqq.me"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s (origin=%s): expected 200, got %d", path, origin, rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
				t.Fatalf("%s (origin=%s): expected ACAO=*, got %q", path, origin, got)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
				t.Fatalf("%s (origin=%s): static asset must never carry Allow-Credentials, got %q", path, origin, got)
			}
		}
	}

	// 控制台 /v1/* 仍严禁放行 http:// 或 null 来源。
	for _, origin := range []string{"http://tj.tqq.me", "null"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("/v1/* must reject origin=%s, got ACAO=%q", origin, got)
		}
	}
}
