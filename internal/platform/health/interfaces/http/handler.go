package http

import (
	"context"
	"time"

	"github.com/labstack/echo/v5"

	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 暴露探针端点 /v1/health/drain，为全仓唯一不带业务域段的 /v1 端点（规范 §7.1）。
type Handler struct {
	cacheStore cache.Store
}

func NewHandler() *Handler {
	return &Handler{}
}

// WithCacheStore 挂载可选 Redis 状态探测，未配置时汇报 disabled。
func (h *Handler) WithCacheStore(store cache.Store) *Handler {
	h.cacheStore = store
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: probe
	e.GET("/v1/health/drain", h.HealthDrain)
}

func (h *Handler) HealthDrain(c *echo.Context) error {
	redisStatus := "disabled"
	if h.cacheStore != nil && h.cacheStore.Enabled() {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 500*time.Millisecond)
		err := h.cacheStore.Ping(ctx)
		cancel()
		if err != nil {
			redisStatus = "down"
		} else {
			redisStatus = "up"
		}
	}
	return response.Success(c, map[string]string{
		"status":   "ok",
		"database": "up",
		"redis":    redisStatus,
	})
}
