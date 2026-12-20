package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"umami-go/shared/infrastructure/cache"
)

type stubDBPinger struct {
	primaryErr error
	hasReplica bool
	replicaErr error
}

func (s *stubDBPinger) PingPrimary(context.Context) error {
	return s.primaryErr
}

func (s *stubDBPinger) PingReplica(context.Context) (bool, error) {
	return s.hasReplica, s.replicaErr
}

type stubCacheStore struct {
	enabled bool
	pingErr error
}

func (s *stubCacheStore) Enabled() bool                                               { return s.enabled }
func (s *stubCacheStore) Ping(context.Context) error                                  { return s.pingErr }
func (s *stubCacheStore) Get(context.Context, string) ([]byte, bool, error)           { return nil, false, nil }
func (s *stubCacheStore) Set(context.Context, string, []byte, time.Duration) error    { return nil }
func (s *stubCacheStore) Delete(context.Context, ...string) error                     { return nil }
func (s *stubCacheStore) DeleteByPrefix(context.Context, string) error                { return nil }
func (s *stubCacheStore) AllowTokenBucket(context.Context, string, float64, float64, int, time.Time) (bool, int, error) {
	return true, 0, nil
}
func (s *stubCacheStore) Close() error { return nil }

var _ cache.Store = (*stubCacheStore)(nil)

func TestHealthDrainProbeStates(t *testing.T) {
	t.Run("healthy primary with replica and redis", func(t *testing.T) {
		e := echo.New()
		h := NewHandler().
			WithDatabasePinger(&stubDBPinger{hasReplica: true}).
			WithCacheStore(&stubCacheStore{enabled: true})
		h.RegisterRoutes(e)

		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["status"] != "ok" || body["database"] != "up" || body["replica"] != "up" || body["redis"] != "up" {
			t.Fatalf("unexpected body: %+v", body)
		}
	})

	t.Run("optional replica and redis degraded keep 200 when primary healthy", func(t *testing.T) {
		e := echo.New()
		h := NewHandler().
			WithDatabasePinger(&stubDBPinger{hasReplica: true, replicaErr: errors.New("replica lag")}).
			WithCacheStore(&stubCacheStore{enabled: true, pingErr: errors.New("redis down")})
		h.RegisterRoutes(e)

		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["status"] != "ok" || body["database"] != "up" || body["replica"] != "down" || body["redis"] != "down" {
			t.Fatalf("unexpected body: %+v", body)
		}
	})

	t.Run("primary database down returns 503 degraded", func(t *testing.T) {
		e := echo.New()
		h := NewHandler().WithDatabasePinger(&stubDBPinger{primaryErr: errors.New("connection refused")})
		h.RegisterRoutes(e)

		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 when primary down, got %d", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["status"] != "degraded" || body["database"] != "down" {
			t.Fatalf("unexpected body: %+v", body)
		}
	})

	t.Run("draining returns 503 even while primary is up", func(t *testing.T) {
		e := echo.New()
		h := NewHandler().WithDatabasePinger(&stubDBPinger{})
		h.RegisterRoutes(e)
		h.MarkDraining()
		if !h.IsDraining() {
			t.Fatalf("expected IsDraining to be true")
		}

		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 during drain, got %d", rec.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["status"] != "draining" || body["database"] != "up" {
			t.Fatalf("unexpected body: %+v", body)
		}
	})
}
