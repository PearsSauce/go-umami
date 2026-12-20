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

	eventdomain "umami-go/internal/ingest/event/domain"
)

type stubWebsiteLookup struct {
	active map[uuid.UUID]bool
	calls  int
}

func (s *stubWebsiteLookup) ExistsActive(_ context.Context, websiteID uuid.UUID) (bool, error) {
	s.calls++
	return s.active[websiteID], nil
}

type stubEventBuffer struct {
	events []eventdomain.NormalizedEvent
}

func (b *stubEventBuffer) Append(events ...eventdomain.NormalizedEvent) error {
	b.events = append(b.events, events...)
	return nil
}

func (b *stubEventBuffer) DequeueBatch(int) ([]eventdomain.NormalizedEvent, func() error, error) {
	return nil, func() error { return nil }, nil
}

func (b *stubEventBuffer) PendingCount() int { return len(b.events) }
func (b *stubEventBuffer) Close() error      { return nil }

type countingGeoLocator struct {
	calls int
	loc   eventdomain.GeoLocation
}

func (g *countingGeoLocator) Lookup(_ context.Context, _ string) eventdomain.GeoLocation {
	g.calls++
	return g.loc
}

type stubRateLimiter struct {
	allow    bool
	retrySec int
}

func (l *stubRateLimiter) Allow(_ uuid.UUID, _ int, _ time.Time) (bool, int) {
	return l.allow, l.retrySec
}

func TestSendAndBatchDeferGeoLookupUntilAccepted(t *testing.T) {
	siteID := uuid.New()
	lat, lng := 30.2875, 120.1536
	sites := &stubWebsiteLookup{active: map[uuid.UUID]bool{siteID: true}}
	buf := &stubEventBuffer{}
	geo := &countingGeoLocator{
		loc: eventdomain.GeoLocation{
			Country:   "cn",
			Region:    "浙江",
			City:      "杭州",
			Latitude:  &lat,
			Longitude: &lng,
		},
	}
	lim := &stubRateLimiter{allow: true}

	e := echo.New()
	NewHandler(sites, buf, "test-salt").
		WithGeoLocator(geo).
		WithRateLimiter(lim).
		RegisterRoutes(e)

	postSend := func(ua, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/send", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		req.RemoteAddr = "1.2.3.4:12345"
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}

	// 1. 爬虫流量在过滤阶段短路，严禁触发 GeoIP 与站点查询。
	recBot := postSend("Mozilla/5.0 (compatible; Googlebot/2.1)", `{"type":"event","payload":{"website":"`+siteID.String()+`","url":"/bot"}}`)
	if recBot.Code != http.StatusOK || geo.calls != 0 || sites.calls != 0 {
		t.Fatalf("bot request should short-circuit before lookup/geo: code=%d geo=%d sites=%d", recBot.Code, geo.calls, sites.calls)
	}

	// 2. 未知站点返回 404，严禁触发 GeoIP。
	unknownID := uuid.New()
	recUnknown := postSend("Mozilla/5.0 Chrome/130.0", `{"type":"event","payload":{"website":"`+unknownID.String()+`","url":"/x"}}`)
	if recUnknown.Code != http.StatusNotFound || geo.calls != 0 {
		t.Fatalf("unknown site expected 404 and 0 geo calls, got code=%d geo=%d", recUnknown.Code, geo.calls)
	}

	// 3. 被限流请求返回 429 + Retry-After，严禁触发 GeoIP。
	lim.allow = false
	lim.retrySec = 12
	recRL := postSend("Mozilla/5.0 Chrome/130.0", `{"type":"event","payload":{"website":"`+siteID.String()+`","url":"/rl"}}`)
	if recRL.Code != http.StatusTooManyRequests || recRL.Header().Get("Retry-After") != "12" || geo.calls != 0 {
		t.Fatalf("rate-limited request expected 429 and 0 geo calls, got code=%d ra=%q geo=%d", recRL.Code, recRL.Header().Get("Retry-After"), geo.calls)
	}

	// 4. 正常放行请求触发 1 次 GeoIP 并规范化回填地理字段。
	lim.allow = true
	recOK := postSend("Mozilla/5.0 Chrome/130.0", `{"type":"event","payload":{"website":"`+siteID.String()+`","url":"/ok"}}`)
	if recOK.Code != http.StatusOK || geo.calls != 1 || len(buf.events) != 1 {
		t.Fatalf("accepted send expected 200, 1 geo call, 1 buffered event; got code=%d geo=%d buf=%d", recOK.Code, geo.calls, len(buf.events))
	}
	if buf.events[0].Country != "CN" || buf.events[0].City != "杭州" || buf.events[0].Latitude == nil {
		t.Fatalf("geo fields not applied on accepted event: %+v", buf.events[0])
	}

	// 5. Batch 全部被过滤或限流时 0 次 GeoIP；含 2 条放行事件时仅执行 1 次 GeoIP 并回填到全部事件。
	geo.calls = 0
	buf.events = nil
	batchReqBot := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewBufferString(`[{"type":"event","payload":{"website":"`+siteID.String()+`","url":"/a"}}]`))
	batchReqBot.Header.Set("Content-Type", "application/json")
	batchReqBot.Header.Set("User-Agent", "curl/8.0")
	recBatchBot := httptest.NewRecorder()
	e.ServeHTTP(recBatchBot, batchReqBot)
	if recBatchBot.Code != http.StatusOK || geo.calls != 0 {
		t.Fatalf("bot batch expected 0 geo calls, got code=%d geo=%d", recBatchBot.Code, geo.calls)
	}

	batchPayload := `[{"type":"event","payload":{"website":"` + siteID.String() + `","url":"/b1"}},{"type":"event","payload":{"website":"` + siteID.String() + `","url":"/b2"}}]`
	batchReqOK := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewBufferString(batchPayload))
	batchReqOK.Header.Set("Content-Type", "application/json")
	batchReqOK.Header.Set("User-Agent", "Mozilla/5.0 Chrome/130.0")
	recBatchOK := httptest.NewRecorder()
	e.ServeHTTP(recBatchOK, batchReqOK)
	if recBatchOK.Code != http.StatusOK || geo.calls != 1 || len(buf.events) != 2 {
		t.Fatalf("accepted batch expected 200, 1 geo call, 2 events; got code=%d geo=%d buf=%d", recBatchOK.Code, geo.calls, len(buf.events))
	}
	if buf.events[0].Country != "CN" || buf.events[1].Country != "CN" {
		t.Fatalf("expected geo applied to all accepted batch events: %+v", buf.events)
	}
}
