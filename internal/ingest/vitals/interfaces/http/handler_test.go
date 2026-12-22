package http

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsratelimit "umami-go/internal/ingest/vitals/infrastructure/ratelimit"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
)

type stubVitalsSites struct {
	calls int
}

func (s *stubVitalsSites) ExistsActive(context.Context, uuid.UUID) (bool, error) {
	s.calls++
	return true, nil
}

func TestReportVitalsEnforcesSiteRateLimiter(t *testing.T) {
	siteID := uuid.New()
	sites := &stubVitalsSites{}
	spool := vitalsworker.NewSpool(nil, time.Second)
	limiter := vitalsratelimit.NewVitalsLimiter(nil, 0.001, 2)

	e := echo.New()
	NewHandler(sites, spool).WithRateLimiter(limiter).RegisterRoutes(e)

	body := `{"website":"` + siteID.String() + `","url":"/home","metrics":[{"metric":"LCP","value":1800},{"metric":"CLS","value":0.05}]}`
	req1 := httptest.NewRequest(http.MethodPost, "/api/vitals", bytes.NewBufferString(body))
	req1.Header.Set("Content-Type", "application/json")
	rec1 := httptest.NewRecorder()
	e.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first batch of 2 metrics expected 200, got %d body=%s", rec1.Code, rec1.Body.String())
	}
	if sites.calls != 1 {
		t.Fatalf("expected 1 site lookup on allowed request, got %d", sites.calls)
	}

	// 令牌耗尽后的后续上报在触达站点查询前即返回 429 + Retry-After。
	req2 := httptest.NewRequest(http.MethodPost, "/api/vitals", bytes.NewBufferString(body))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	e.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second batch expected 429, got %d body=%s", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429 response")
	}
	if sites.calls != 1 {
		t.Fatalf("rate-limited request must not invoke website lookup, got calls=%d", sites.calls)
	}
}

func TestReportVitalsRejectsWholeRequestOnQueueCapacity(t *testing.T) {
	spool := vitalsworker.NewSpool(nil, time.Hour)
	if !spool.EnqueueBatch(make([]vitalsdomain.VitalRecord, 4095)) {
		t.Fatal("cannot prime queue")
	}
	e := echo.New()
	NewHandler(&stubVitalsSites{}, spool).RegisterRoutes(e)
	body := `{"website":"` + uuid.NewString() + `","url":"/home","metrics":[{"metric":"LCP","value":1800},{"metric":"CLS","value":0.05}]}`
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/vitals", bytes.NewBufferString(body)))
	if rec.Code != http.StatusServiceUnavailable || spool.PendingCount() != 4095 {
		t.Fatalf("expected 503 with both items rejected, got status=%d pending=%d", rec.Code, spool.PendingCount())
	}
}
