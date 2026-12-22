package http

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"umami-go/internal/platform/health/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

type snapshotReader interface{ Latest() *domain.Snapshot }

type RuntimeHandler struct {
	monitor snapshotReader
	authMW  echo.MiddlewareFunc
	token   string
}

func NewRuntimeHandler(monitor snapshotReader, authMW echo.MiddlewareFunc, env config.EnvConfig) *RuntimeHandler {
	return &RuntimeHandler{monitor: monitor, authMW: authMW, token: env.MetricsBearerToken}
}

func (h *RuntimeHandler) RegisterRoutes(e *echo.Echo) {
	// perm: platform.health.read
	e.GET("/v1/platform/health/admin/runtime", h.Runtime, h.authMW)
	// perm: platform.health.read
	e.GET("/v1/platform/health/admin/metrics", h.Metrics, h.metricsAuth)
}

func (h *RuntimeHandler) Runtime(c *echo.Context) error {
	p, ok := auth.PrincipalFromContext(c)
	if !ok || !p.IsInteractiveAdmin() {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	s := h.monitor.Latest()
	if s == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	return response.Success(c, s)
}

// 指标抓取使用仅适用于本路由的部署密钥，避免将管理员会话或分析密钥交给采集器。
func (h *RuntimeHandler) metricsAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		raw, ok := strings.CutPrefix(c.Request().Header.Get("Authorization"), "Bearer ")
		if len(h.token) < 32 || !ok || subtle.ConstantTimeCompare([]byte(raw), []byte(h.token)) != 1 {
			return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
		}
		return next(c)
	}
}

func (h *RuntimeHandler) Metrics(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	s := h.monitor.Latest()
	if s == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	return c.Blob(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", metrics(s))
}

func metrics(s *domain.Snapshot) []byte {
	var b strings.Builder
	emit := func(key string, v any) { fmt.Fprintf(&b, "umami_%s %v\n", key, v) }
	emit("runtime_sample_timestamp_seconds", s.SampledAt.Unix())
	emit("gc_consecutive_failures", s.GCFailures)
	emit(fmt.Sprintf("database_status{status=%q}", s.DatabaseStatus), 1)
	for _, q := range s.Queues {
		queue := func(key string, v any) { emit(fmt.Sprintf("queue_%s{queue=%q}", key, q.Name), v) }
		queue("pending", q.Pending)
		queue("oldest_seconds", q.Age)
		queue("flush_failures_total", q.Failures)
		queue("flush_successes_total", q.Successes)
		queue("flush_failure_ratio_5m", q.FailureRatio)
		queue("dropped_total", q.Dropped)
		queue("rejected_total", q.Rejected)
		queue("persistent", boolNumber(q.Persistent))
		queue("stopped", boolNumber(q.Stopped))
		if q.CapacityBytes > 0 {
			queue("used_bytes", q.UsedBytes)
			queue("capacity_bytes", q.CapacityBytes)
		} else {
			queue("capacity", q.Capacity)
		}
	}
	for _, p := range s.Pools {
		emit(fmt.Sprintf("pool_acquired{pool=%q}", p.Name), p.Acquired)
		emit(fmt.Sprintf("pool_capacity{pool=%q}", p.Name), p.Capacity)
	}
	emit("backlog_probe_success", boolNumber(s.Backlog != nil))
	if b := s.Backlog; b != nil {
		emit("rollup_pending_batches", b.Batches)
		emit("rollup_lag_seconds", b.RollupSeconds)
		emit("pending_backfills", b.Backfills)
		emit("backfill_age_seconds", b.BackfillSeconds)
		emit("compression_failed_jobs", b.FailedCompression)
	}
	if s.ReplicaLag != nil {
		emit("replica_lag_seconds", *s.ReplicaLag)
	}
	for _, a := range s.Alerts {
		emit(fmt.Sprintf("runtime_alert{source=%q,code=%q,severity=%q}", a.Source, a.Code, a.Level), 1)
	}
	return []byte(b.String())
}

func boolNumber(v bool) int {
	if v {
		return 1
	}
	return 0
}
