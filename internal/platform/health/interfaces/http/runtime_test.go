package http

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"umami-go/internal/platform/health/domain"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/http/auth"
)

type runtimeFixture struct{ sample *domain.Snapshot }

func (s runtimeFixture) Latest() *domain.Snapshot { return s.sample }
func (runtimeFixture) Verify(_ context.Context, token string, _ time.Time) (auth.Principal, error) {
	p := auth.Principal{ID: uuid.New(), Role: "admin"}
	switch token {
	case "operator":
	case "ordinary":
		p.Role = "user"
	case "key":
		p.AuthKind = "apikey"
	default:
		return auth.Principal{}, errors.New("invalid session")
	}
	return p, nil
}

func TestRuntimeAccessAndMetrics(t *testing.T) {
	fixture := runtimeFixture{&domain.Snapshot{SampledAt: time.Now().UTC(), DatabaseStatus: "ready",
		Queues: []domain.Queue{{Name: "vitals", Pending: 32, Failures: 3, Dropped: 1, Capacity: 64}},
		Alerts: []domain.Alert{{Code: "loss", Source: "vitals", Level: "critical"}},
	}}
	secret := strings.Repeat("s", 40)
	for _, tc := range []struct {
		path, token, configured string
		status                  int
		want                    string
	}{
		{"runtime", "", "", 401, ""}, {"runtime", "ordinary", "", 403, ""}, {"runtime", "key", "", 403, ""},
		{"runtime", secret, secret, 401, ""}, {"runtime", "operator", secret, 200, `"pending":32`},
		{"metrics", "operator", secret, 401, ""}, {"metrics", secret, "", 401, ""}, {"metrics", "short", "short", 401, ""},
		{"metrics", secret, secret, 200, `umami_queue_dropped_total{queue="vitals"} 1`},
	} {
		e := echo.New()
		h := NewRuntimeHandler(fixture, auth.Middleware(fixture), config.EnvConfig{MetricsBearerToken: tc.configured})
		h.RegisterRoutes(e)
		req := httptest.NewRequest("GET", "/v1/platform/health/admin/"+tc.path, nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != tc.status || !strings.Contains(body, tc.want) || strings.Contains(body, secret) {
			t.Fatalf("%s: %d %q", tc.path, rec.Code, body)
		}
		if tc.path == "metrics" && rec.Code == 200 && (!strings.Contains(body, `umami_runtime_alert{source="vitals",code="loss",severity="critical"} 1`) || strings.Contains(body, "umami_rollup_pending_batches")) {
			t.Fatalf("missing alert or misleading zero: %s", body)
		}
	}
}
