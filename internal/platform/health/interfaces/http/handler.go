package http

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/labstack/echo/v5"

	healthdomain "umami-go/internal/platform/health/domain"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/http/response"
)

const healthProbeTimeout = 500 * time.Millisecond

// Handler 暴露探针端点 /v1/health/drain，为全仓唯一不带业务域段的 /v1 端点（规范 §7.1）。
// 探针实时执行主库（及可选只读副本与 Redis）连通探测，并在优雅停机摘流期间固定返回 503。
type Handler struct {
	dbPinger   healthdomain.DatabasePinger
	cacheStore cache.Store
	draining   atomic.Bool
}

func NewHandler() *Handler {
	return &Handler{}
}

// WithDatabasePinger 挂载真实主库与可选只读副本探测窄口，消除硬编码假健康回报。
func (h *Handler) WithDatabasePinger(pinger healthdomain.DatabasePinger) *Handler {
	h.dbPinger = pinger
	return h
}

// WithCacheStore 挂载可选 Redis 状态探测，未配置时汇报 disabled。
func (h *Handler) WithCacheStore(store cache.Store) *Handler {
	h.cacheStore = store
	return h
}

// MarkDraining 将当前实例标记为正在摘流；此后 /v1/health/drain 立即返回 503 通知负载均衡停止派发新流量。
func (h *Handler) MarkDraining() {
	h.draining.Store(true)
}

// IsDraining 返回当前实例是否已进入停机摘流状态。
func (h *Handler) IsDraining() bool {
	return h.draining.Load()
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: probe
	e.GET("/v1/health/drain", h.HealthDrain)
}

func (h *Handler) HealthDrain(c *echo.Context) error {
	reqCtx := c.Request().Context()

	dbStatus := "up"
	replicaStatus := "disabled"
	if h.dbPinger != nil {
		pCtx, pCancel := context.WithTimeout(reqCtx, healthProbeTimeout)
		if err := h.dbPinger.PingPrimary(pCtx); err != nil {
			dbStatus = "down"
		}
		pCancel()

		rCtx, rCancel := context.WithTimeout(reqCtx, healthProbeTimeout)
		configured, rErr := h.dbPinger.PingReplica(rCtx)
		rCancel()
		if configured {
			if rErr != nil {
				replicaStatus = "down"
			} else {
				replicaStatus = "up"
			}
		}
	}

	redisStatus := "disabled"
	if h.cacheStore != nil && h.cacheStore.Enabled() {
		ctx, cancel := context.WithTimeout(reqCtx, healthProbeTimeout)
		err := h.cacheStore.Ping(ctx)
		cancel()
		if err != nil {
			redisStatus = "down"
		} else {
			redisStatus = "up"
		}
	}

	if h.draining.Load() {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{
			"status":   "draining",
			"database": dbStatus,
			"replica":  replicaStatus,
			"redis":    redisStatus,
		})
	}
	if dbStatus != "up" {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{
			"status":   "degraded",
			"database": dbStatus,
			"replica":  replicaStatus,
			"redis":    redisStatus,
		})
	}

	return response.Success(c, map[string]string{
		"status":   "ok",
		"database": dbStatus,
		"replica":  replicaStatus,
		"redis":    redisStatus,
	})
}
