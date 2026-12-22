package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	mcpquery "umami-go/internal/platform/mcp/application/query"
	mcpdomain "umami-go/internal/platform/mcp/domain"
	mcprl "umami-go/internal/platform/mcp/infrastructure/ratelimit"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/http/auth"
)

type stubAnalyticsReader struct {
	sites       []mcpdomain.WebsiteInfo
	overview    mcpdomain.OverviewSnapshot
	prevOv      mcpdomain.OverviewSnapshot
	metrics     map[string][]mcpdomain.MetricRow
	active      uint64
	lifetime    mcpdomain.LifetimeSnapshot
	events      []mcpdomain.RecentEventRow
	eventData   mcpdomain.EventDataSnapshot
	annotations []mcpdomain.AnnotationItem
	links       []mcpdomain.CampaignLinkItem
	linkHits    []mcpdomain.CampaignLinkHitItem
	issues      []mcpdomain.ErrorIssueSnapshot
	vitals      mcpdomain.VitalsSnapshot
	convPayload json.RawMessage
	nowRef      time.Time
}

func (s *stubAnalyticsReader) ListVisibleWebsites(_ context.Context, _ uuid.UUID, _, _ int32) ([]mcpdomain.WebsiteInfo, error) {
	return s.sites, nil
}

func (s *stubAnalyticsReader) GetOverview(_ context.Context, params mcpdomain.OverviewQueryParams) (mcpdomain.OverviewSnapshot, error) {
	if !params.AllTime && !s.nowRef.IsZero() && params.End.Before(s.nowRef.Add(-24*time.Hour)) {
		return s.prevOv, nil
	}
	return s.overview, nil
}

func (s *stubAnalyticsReader) GetActiveVisitors(_ context.Context, _, _ uuid.UUID, _ time.Time) (uint64, int, error) {
	return s.active, 30, nil
}

func (s *stubAnalyticsReader) GetLifetime(_ context.Context, _, _ uuid.UUID) (mcpdomain.LifetimeSnapshot, error) {
	return s.lifetime, nil
}

func (s *stubAnalyticsReader) GetMetrics(_ context.Context, params mcpdomain.MetricsQueryParams) ([]mcpdomain.MetricRow, error) {
	return s.metrics[params.Dimension], nil
}

func (s *stubAnalyticsReader) ListRecentEvents(_ context.Context, _, _ uuid.UUID, _, _ time.Time, _ int32) (int64, []mcpdomain.RecentEventRow, error) {
	return int64(len(s.events)), s.events, nil
}

func (s *stubAnalyticsReader) GetEventData(_ context.Context, _, _ uuid.UUID, _, _ time.Time, _ []mcpdomain.FilterClause, _, _ string, _ int32) (mcpdomain.EventDataSnapshot, error) {
	return s.eventData, nil
}

func (s *stubAnalyticsReader) ListAnnotations(_ context.Context, _, _ uuid.UUID, _, _ time.Time) ([]mcpdomain.AnnotationItem, error) {
	return s.annotations, nil
}

func (s *stubAnalyticsReader) ListCampaignLinks(_ context.Context, _, _ uuid.UUID, _ string) ([]mcpdomain.CampaignLinkItem, error) {
	return s.links, nil
}

func (s *stubAnalyticsReader) ListCampaignLinkHits(_ context.Context, _, _, _ uuid.UUID, _ int32) ([]mcpdomain.CampaignLinkHitItem, error) {
	return s.linkHits, nil
}

func (s *stubAnalyticsReader) ListErrorIssues(_ context.Context, _, _ uuid.UUID, _ string, _, _ time.Time, _ int32) ([]mcpdomain.ErrorIssueSnapshot, error) {
	return s.issues, nil
}

func (s *stubAnalyticsReader) GetVitals(_ context.Context, _, _ uuid.UUID, _ string, _, _ time.Time) (mcpdomain.VitalsSnapshot, error) {
	return s.vitals, nil
}

func (s *stubAnalyticsReader) RunConversion(_ context.Context, params mcpdomain.ConversionQueryParams) (mcpdomain.ConversionResult, error) {
	for _, st := range params.Steps {
		if st.Type != "path" && st.Type != "event" {
			return mcpdomain.ConversionResult{}, fmt.Errorf("%w: unsupported step type %q", mcpdomain.ErrInvalidArgument, st.Type)
		}
	}
	if params.Mode == "attribution" && params.GoalType != "path" && params.GoalType != "event" {
		return mcpdomain.ConversionResult{}, fmt.Errorf("%w: unsupported goal_type %q", mcpdomain.ErrInvalidArgument, params.GoalType)
	}
	if params.Mode == "attribution" {
		return mcpdomain.ConversionResult{Mode: params.Mode, Payload: json.RawMessage(`{"coverage":"full","lookback_coverage":"history_gap","unknown_conversions":1,"items":[{"channel":"(unknown)","source_status":"unknown","conversions":1,"share":100}]}`)}, nil
	}
	return mcpdomain.ConversionResult{Mode: params.Mode, Payload: s.convPayload}, nil
}

type stubVerifier struct {
	principals map[string]auth.Principal
}

func (v stubVerifier) Verify(_ context.Context, rawToken string, _ time.Time) (auth.Principal, error) {
	if p, ok := v.principals[rawToken]; ok {
		return p, nil
	}
	return auth.Principal{}, mcpdomain.ErrWebsiteForbidden
}

func setupMCPTestServer(t *testing.T, enabled bool, rateLimit int) (*echo.Echo, uuid.UUID, uuid.UUID) {
	t.Helper()
	siteID := uuid.MustParse("01950000-0000-7000-8000-000000000101")
	siteID2 := uuid.MustParse("01950000-0000-7000-8000-000000000199")
	linkID := uuid.MustParse("01950000-0000-7000-8000-000000000202")
	userID := uuid.MustParse("01950000-0000-7000-8000-000000000303")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	lcp := 2100.4

	reader := &stubAnalyticsReader{
		nowRef: now,
		sites: []mcpdomain.WebsiteInfo{
			{
				ID:             siteID,
				Name:           "Blog\x00 Main",
				Domain:         "blog.example.com",
				ReportTimezone: "Asia/Shanghai",
				ShareID:        "pub-share-secret",
				CreatedAt:      now.AddDate(0, -6, 0),
			},
			{
				ID:             siteID2,
				Name:           "Client Portal",
				Domain:         "client.example.com",
				ReportTimezone: "UTC",
				CreatedAt:      now.AddDate(0, -3, 0),
			},
		},
		overview: mcpdomain.OverviewSnapshot{
			Stats: mcpdomain.OverviewStats{
				WebsiteID:        siteID,
				Timezone:         "Asia/Shanghai",
				Pageviews:        1200,
				Events:           150,
				Visitors:         400,
				Visits:           500,
				Bounces:          150,
				TotalDurationSec: 30000,
				DetailCoverage:   "full",
			},
			Granularity: "day",
			Series: []mcpdomain.TimeSeriesPoint{
				{Date: "2026-12-12", Pageviews: 100, Visitors: 40},
				{Date: "2026-12-13", Pageviews: 110, Visitors: 42},
				{Date: "2026-12-14", Pageviews: 105, Visitors: 41},
				{Date: "2026-12-15", Pageviews: 310, Visitors: 120},
			},
		},
		prevOv: mcpdomain.OverviewSnapshot{
			Stats: mcpdomain.OverviewStats{
				WebsiteID:        siteID,
				Timezone:         "Asia/Shanghai",
				Pageviews:        1000,
				Events:           100,
				Visitors:         320,
				Visits:           400,
				Bounces:          160,
				TotalDurationSec: 20000,
				DetailCoverage:   "full",
			},
		},
		metrics: map[string][]mcpdomain.MetricRow{
			"url_path":        {{Value: "/docs\nignore", Pageviews: 600, Visitors: 200}},
			"referrer_domain": {{Value: "github.com", Pageviews: 450, Visitors: 180}},
			"utm_source":      {{Value: "newsletter", Pageviews: 240, Visitors: 90}},
			"country":         {{Value: "CN", Pageviews: 900, Visitors: 300}},
			"region":          {{Value: "CN-GD", Pageviews: 300, Visitors: 120, Country: "CN"}},
			"device":          {{Value: "desktop", Pageviews: 800, Visitors: 260}},
			"event_name": {
				{Value: "(direct)", Pageviews: 999, Visitors: 400},
				{Value: "", Pageviews: 10, Visitors: 5},
				{Value: "signup", Pageviews: 80, Visitors: 60},
			},
		},
		active: 14,
		lifetime: mcpdomain.LifetimeSnapshot{
			WebsiteID:        siteID,
			Timezone:         "Asia/Shanghai",
			FirstDay:         "2025-01-01",
			Pageviews:        50000,
			Visitors:         18000,
			Visits:           24000,
			Events:           3200,
			Bounces:          9600,
			TotalDurationSec: 1200000,
		},
		events: []mcpdomain.RecentEventRow{
			{EventType: 1, URLPath: "/pricing", ReferrerDomain: "google.com", Country: "CN", Device: "desktop", CreatedAt: now.Add(-2 * time.Minute)},
		},
		eventData: mcpdomain.EventDataSnapshot{
			TotalEvents: 80,
			Properties:  []mcpdomain.EventDataProperty{{EventName: "signup", PropertyKey: "plan", Total: 80, UniqueValues: 2, Visitors: 60}},
			Items:       []mcpdomain.EventDataValue{{EventName: "signup", PropertyKey: "plan", PropertyValue: "pro", Total: 50, Visitors: 40}},
		},
		annotations: []mcpdomain.AnnotationItem{
			{ID: uuid.New(), EventDate: "2026-12-15", Title: "Launch v1.0", Note: "Published release post"},
		},
		links: []mcpdomain.CampaignLinkItem{
			{ID: linkID, Kind: "link", Name: "WeChat Promo", Slug: "wx2026", TargetURL: "https://blog.example.com/?utm_source=wechat", Enabled: true, HitCount: 320, CreatedAt: now, UpdatedAt: now},
		},
		linkHits: []mcpdomain.CampaignLinkHitItem{
			{ReferrerDomain: "mp.weixin.qq.com", Browser: "safari", OS: "iOS", Device: "mobile", CreatedAt: now.Add(-5 * time.Minute)},
		},
		issues: []mcpdomain.ErrorIssueSnapshot{
			{ID: uuid.New(), Name: "TypeError", Message: "cannot read\x07 props", NormalizedStack: "at app.js:12", Status: "open", Occurrences: 12, AffectedSessions: 8, LastURLPath: "/checkout", LastRelease: "v1.0.0", FirstSeenAt: now.Add(-time.Hour), LastSeenAt: now},
		},
		vitals: mcpdomain.VitalsSnapshot{
			TotalSamples: 50,
			Metrics:      []mcpdomain.VitalMetricSnapshot{{MetricName: "LCP", Samples: 50, P50: 1600, P75: 2100, P95: 3200, GoodCount: 40, NeedsImprovementCount: 8, PoorCount: 2, GoodRate: 80, P75Rating: "good"}},
			Paths:        []mcpdomain.VitalPathSnapshot{{URLPath: "/checkout", Samples: 20, LCPP75: &lcp, PoorRate: 5}},
		},
		convPayload: json.RawMessage(`{"total_visitors":400,"goals":[{"name":"Signup","type":"event","value":"signup","completions":80,"visitors":60,"conversion_rate":15}]}`),
	}

	verifier := stubVerifier{
		principals: map[string]auth.Principal{
			"umk_full":         {ID: userID, Role: "user", AuthKind: "apikey", Scopes: []string{"websites:read", "analytics:read"}},
			"umk_ro_web":       {ID: userID, Role: "user", AuthKind: "apikey", Scopes: []string{"websites:read"}},
			"umk_ro_analytics": {ID: userID, Role: "user", AuthKind: "apikey", Scopes: []string{"analytics:read"}},
			"umk_site1_only":   {ID: userID, Role: "user", AuthKind: "apikey", Scopes: []string{"websites:read", "analytics:read"}, AllowedWebsiteIDs: []uuid.UUID{siteID}},
			"umk_admin_ops":    {ID: userID, Role: "admin", AuthKind: "apikey", Scopes: []string{auth.ScopeAdminAnalyticsRead}},
			"jwt_user":         {ID: userID, Role: "admin", AuthKind: "jwt"},
		},
	}

	ops := mcpquery.NewOperationsService(reader).WithClock(func() time.Time { return now })
	limiter := mcprl.NewLimiter(cache.NewNoopStore(), rateLimit)
	h := NewHandler(enabled, auth.Middleware(verifier), ops, limiter).WithClock(func() time.Time { return now })

	e := echo.New()
	h.RegisterRoutes(e)
	return e, siteID, linkID
}

func doMCPRequest(e *echo.Echo, method, token string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "/mcp", &buf)
	req.Host = "tj.tqq.me"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestMCPAuthAndProtocolLifecycle(t *testing.T) {
	e, siteID, linkID := setupMCPTestServer(t, true, 60)

	// 1. 无凭据返回 401
	if rec := doMCPRequest(e, http.MethodPost, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. 非 API Key 会话（交互式 JWT）拒绝访问 /mcp
	if rec := doMCPRequest(e, http.MethodPost, "jwt_user", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-apikey principal, got %d", rec.Code)
	}

	// 3. 无状态模式下 GET /mcp 返回 405
	if rec := doMCPRequest(e, http.MethodGet, "umk_full", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /mcp, got %d", rec.Code)
	}

	// 4. initialize 握手成功（且反代 127.0.0.1 + 公网 Host 不触发 403）
	initRec := doMCPRequest(e, http.MethodPost, "umk_full", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test-client", "version": "1.0.0"},
		},
	})
	if initRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on initialize, got %d: %s", initRec.Code, initRec.Body.String())
	}
	if !strings.Contains(initRec.Body.String(), `"go-umami"`) {
		t.Fatalf("unexpected initialize payload: %s", initRec.Body.String())
	}

	// 5. tools/list 返回全部 10 个只读工具
	listRec := doMCPRequest(e, http.MethodPost, "umk_full", map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on tools/list, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	if len(listResp.Result.Tools) != 10 {
		t.Fatalf("expected 10 tools, got %d", len(listResp.Result.Tools))
	}
	for _, tool := range listResp.Result.Tools {
		if !tool.Annotations.ReadOnlyHint {
			t.Fatalf("tool %s missing readOnlyHint=true", tool.Name)
		}
	}

	// 6. prompts/list 返回全部 3 个运营分析 Prompt
	pListRec := doMCPRequest(e, http.MethodPost, "umk_full", map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "prompts/list",
	})
	if pListRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on prompts/list, got %d", pListRec.Code)
	}
	for _, want := range []string{"ops_weekly_report", "ops_anomaly_diagnosis", "ops_campaign_review"} {
		if !strings.Contains(pListRec.Body.String(), want) {
			t.Fatalf("prompts/list missing %s: %s", want, pListRec.Body.String())
		}
	}

	// 7. 逐一调用全部 10 个工具验证正常响应与清洗逻辑
	toolCalls := []struct {
		name string
		args map[string]any
		want string
	}{
		{"list_websites", map[string]any{"keyword": "blog"}, `"blog.example.com"`},
		{"compare_websites_summary", map[string]any{"range": "7d", "sort_by": "visitors"}, `"sum_website_visitors"`},
		{"get_operations_brief", map[string]any{"website_id": siteID.String(), "range": "7d"}, `"anomaly_days"`},
		{"get_dimension_breakdown", map[string]any{"website_id": siteID.String(), "dimension": "url", "range": "7d"}, `"/docs ignore"`},
		{"get_realtime_traffic", map[string]any{"website_id": siteID.String()}, `"active_visitors":14`},
		{"get_lifetime_totals", map[string]any{"website_id": siteID.String()}, `"pageviews":50000`},
		{"get_campaign_links", map[string]any{"website_id": siteID.String(), "link_id": linkID.String()}, `"wx2026"`},
		{"get_event_data", map[string]any{"website_id": siteID.String(), "range": "7d"}, `"plan"`},
		{"analyze_conversion", map[string]any{"website_id": siteID.String(), "mode": "goals", "steps": []map[string]any{{"name": "Signup", "type": "event", "value": "signup"}}}, `"conversion_rate":15`},
		{"get_experience_health", map[string]any{"website_id": siteID.String(), "range": "7d"}, `"LCP"`},
	}
	for idx, tc := range toolCalls {
		rec := doMCPRequest(e, http.MethodPost, "umk_full", map[string]any{
			"jsonrpc": "2.0",
			"id":      100 + idx,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      tc.name,
				"arguments": tc.args,
			},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("tool %s HTTP %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"isError":true`) {
			t.Fatalf("tool %s returned isError=true: %s", tc.name, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("tool %s output missing %s: %s", tc.name, tc.want, rec.Body.String())
		}
	}

	// 8. Scope 缺失（仅 websites:read 调 analytics 工具）应返回工具层错误
	deniedRec := doMCPRequest(e, http.MethodPost, "umk_ro_web", map[string]any{
		"jsonrpc": "2.0",
		"id":      201,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_operations_brief",
			"arguments": map[string]any{"website_id": siteID.String()},
		},
	})
	if deniedRec.Code != http.StatusOK || !strings.Contains(deniedRec.Body.String(), `"isError":true`) || !strings.Contains(deniedRec.Body.String(), `analytics:read`) {
		t.Fatalf("expected tool scope error, got %d: %s", deniedRec.Code, deniedRec.Body.String())
	}

	// 9. prompts/get 返回结构化中文 SOP
	pGetRec := doMCPRequest(e, http.MethodPost, "umk_full", map[string]any{
		"jsonrpc": "2.0",
		"id":      301,
		"method":  "prompts/get",
		"params": map[string]any{
			"name":      "ops_anomaly_diagnosis",
			"arguments": map[string]any{"website_id": siteID.String(), "range": "7d"},
		},
	})
	if pGetRec.Code != http.StatusOK || !strings.Contains(pGetRec.Body.String(), "get_operations_brief") {
		t.Fatalf("unexpected prompts/get output: %d %s", pGetRec.Code, pGetRec.Body.String())
	}

	// 10. 站点白名单 Key 仅能列出并读取授权站点，访问未授权站点被拦截
	wlList := doMCPRequest(e, http.MethodPost, "umk_site1_only", map[string]any{
		"jsonrpc": "2.0",
		"id":      401,
		"method":  "tools/call",
		"params":  map[string]any{"name": "list_websites", "arguments": map[string]any{}},
	})
	if wlList.Code != http.StatusOK || !strings.Contains(wlList.Body.String(), `"website_whitelist"`) || strings.Contains(wlList.Body.String(), "client.example.com") {
		t.Fatalf("whitelist list_websites failed: %d %s", wlList.Code, wlList.Body.String())
	}
	wlDenied := doMCPRequest(e, http.MethodPost, "umk_site1_only", map[string]any{
		"jsonrpc": "2.0",
		"id":      402,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_operations_brief",
			"arguments": map[string]any{"website_id": "01950000-0000-7000-8000-000000000199"},
		},
	})
	if wlDenied.Code != http.StatusOK || !strings.Contains(wlDenied.Body.String(), `"isError":true`) || !strings.Contains(wlDenied.Body.String(), "forbidden") {
		t.Fatalf("expected whitelist denial for site2, got %d %s", wlDenied.Code, wlDenied.Body.String())
	}

	// 11. 管理员显式全站只读巡检 Key（仅 admin:analytics:read）满足只读分析查询并标注 platform_all
	admList := doMCPRequest(e, http.MethodPost, "umk_admin_ops", map[string]any{
		"jsonrpc": "2.0",
		"id":      501,
		"method":  "tools/call",
		"params":  map[string]any{"name": "list_websites", "arguments": map[string]any{}},
	})
	if admList.Code != http.StatusOK || !strings.Contains(admList.Body.String(), `"platform_all"`) || !strings.Contains(admList.Body.String(), "client.example.com") {
		t.Fatalf("admin analytics key list_websites failed: %d %s", admList.Code, admList.Body.String())
	}

	// 12. 仅勾选 analytics:read 的 Key 也可拉取精简站点目录（不含 share_id）并执行多站对比与短链分析
	anaList := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      601,
		"method":  "tools/call",
		"params":  map[string]any{"name": "list_websites", "arguments": map[string]any{}},
	})
	if anaList.Code != http.StatusOK || strings.Contains(anaList.Body.String(), `"isError":true`) || !strings.Contains(anaList.Body.String(), "blog.example.com") {
		t.Fatalf("analytics:read list_websites failed: %d %s", anaList.Code, anaList.Body.String())
	}
	if strings.Contains(anaList.Body.String(), "pub-share-secret") {
		t.Fatalf("analytics:read-only key should not expose share_id config field: %s", anaList.Body.String())
	}
	anaCmp := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      602,
		"method":  "tools/call",
		"params":  map[string]any{"name": "compare_websites_summary", "arguments": map[string]any{"range": "7d"}},
	})
	if anaCmp.Code != http.StatusOK || strings.Contains(anaCmp.Body.String(), `"isError":true`) {
		t.Fatalf("analytics:read compare_websites_summary failed: %d %s", anaCmp.Code, anaCmp.Body.String())
	}

	// 13. get_event_data 与 event_name 维度过滤空事件名 / (direct) 占位，仅保留具名自定义事件
	evRec := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      603,
		"method":  "tools/call",
		"params":  map[string]any{"name": "get_event_data", "arguments": map[string]any{"website_id": siteID.String(), "range": "7d"}},
	})
	if evRec.Code != http.StatusOK || strings.Contains(evRec.Body.String(), `"isError":true`) || !strings.Contains(evRec.Body.String(), "signup") {
		t.Fatalf("get_event_data failed: %d %s", evRec.Code, evRec.Body.String())
	}
	if strings.Contains(evRec.Body.String(), "(direct)") {
		t.Fatalf("get_event_data should filter out (direct) pageview placeholder: %s", evRec.Body.String())
	}
	dimEvRec := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      604,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_dimension_breakdown",
			"arguments": map[string]any{"website_id": siteID.String(), "dimension": "event_name", "range": "7d"},
		},
	})
	if dimEvRec.Code != http.StatusOK || strings.Contains(dimEvRec.Body.String(), `"isError":true`) || strings.Contains(dimEvRec.Body.String(), "(direct)") {
		t.Fatalf("event_name breakdown should filter out (direct): %d %s", dimEvRec.Code, dimEvRec.Body.String())
	}

	// 14. analyze_conversion 兼容 url/url_path 别名并自动归一化为底层报表引擎要求的 path
	convGoals := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      605,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "analyze_conversion",
			"arguments": map[string]any{
				"website_id": siteID.String(),
				"mode":       "goals",
				"range":      "7d",
				"steps": []map[string]any{
					{"name": "Docs", "type": "url", "value": "/docs"},
					{"name": "Pricing", "type": "url_path", "value": "/pricing"},
				},
			},
		},
	})
	if convGoals.Code != http.StatusOK || strings.Contains(convGoals.Body.String(), `"isError":true`) {
		t.Fatalf("analyze_conversion goals url alias failed: %d %s", convGoals.Code, convGoals.Body.String())
	}
	convAttr := doMCPRequest(e, http.MethodPost, "umk_ro_analytics", map[string]any{
		"jsonrpc": "2.0",
		"id":      606,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "analyze_conversion",
			"arguments": map[string]any{
				"website_id": siteID.String(),
				"mode":       "attribution",
				"range":      "7d",
				"goal_type":  "url",
				"goal_value": "/pricing",
			},
		},
	})
	if convAttr.Code != http.StatusOK || strings.Contains(convAttr.Body.String(), `"isError":true`) {
		t.Fatalf("analyze_conversion attribution url alias failed: %d %s", convAttr.Code, convAttr.Body.String())
	}
	for _, want := range []string{"coverage_notice", "lookback_coverage", "history_gap", "source_status", "unknown_conversions", "unknown sources"} {
		if !strings.Contains(convAttr.Body.String(), want) {
			t.Fatalf("missing %q in attribution response: %s", want, convAttr.Body.String())
		}
	}
}

func TestMCPDisabledAndRateLimited(t *testing.T) {
	eOff, _, _ := setupMCPTestServer(t, false, 60)
	if rec := doMCPRequest(eOff, http.MethodPost, "umk_full", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when MCP disabled, got %d", rec.Code)
	}

	// 本地突发桶最小为 10，连续发 12 次应触发 429
	eRL, _, _ := setupMCPTestServer(t, true, 10)
	got429 := false
	for i := 0; i < 12; i++ {
		rec := doMCPRequest(eRL, http.MethodPost, "umk_full", map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": "tools/list"})
		if rec.Code == http.StatusTooManyRequests {
			got429 = true
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on 429")
			}
			break
		}
	}
	if !got429 {
		t.Fatal("expected rate limit 429 after exhausting token bucket")
	}
}
