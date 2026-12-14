package http

import (
	"github.com/labstack/echo/v5"

	"umami-go/shared/infrastructure/http/response"
)

// Handler 暴露探针端点 /v1/health/drain，为全仓唯一不带业务域段的 /v1 端点（规范 §7.1）。
type Handler struct{}

func NewHandler() *Handler {
	return &Handler{}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: probe
	e.GET("/v1/health/drain", h.HealthDrain)
}

func (h *Handler) HealthDrain(c *echo.Context) error {
	return response.Success(c, map[string]string{
		"status":   "ok",
		"database": "up",
	})
}
