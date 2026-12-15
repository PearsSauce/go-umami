package http

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// CompatHandler 提供可选的 Umami 生态只读 API 兼容适配层（/api/me、/api/websites/...）。
// 仅开放只读查询并严格复用 JWT 与 umk_* API Key 鉴权与作用域校验，可通过 UMAMI_COMPAT_API_ENABLED=false 完整关闭。
type CompatHandler struct {
	enabled   bool
	overview  *overviewquery.GetOverview
	active    *overviewquery.GetActive
	metrics   *overviewquery.GetMetrics
	eventData *overviewquery.GetEventData
	websites  overviewdomain.VisibleWebsitesReader
	authMW    echo.MiddlewareFunc
}

func NewCompatHandler(
	enabled bool,
	overview *overviewquery.GetOverview,
	active *overviewquery.GetActive,
	metrics *overviewquery.GetMetrics,
	eventData *overviewquery.GetEventData,
	websites overviewdomain.VisibleWebsitesReader,
	authMW echo.MiddlewareFunc,
) *CompatHandler {
	return &CompatHandler{
		enabled:   enabled,
		overview:  overview,
		active:    active,
		metrics:   metrics,
		eventData: eventData,
		websites:  websites,
		authMW:    authMW,
	}
}

// RegisterRoutes 按 UMAMI_COMPAT_API_ENABLED 开关按需注册 Umami 只读兼容端点。
func (h *CompatHandler) RegisterRoutes(e *echo.Echo) {
	if !h.enabled {
		return
	}
	// public-protocol: umami-compat-me
	e.GET("/api/me", h.Me, h.authMW)
	// public-protocol: umami-compat-websites
	e.GET("/api/websites", h.ListWebsites, h.authMW)
	// public-protocol: umami-compat-active
	e.GET("/api/websites/:website_id/active", h.Active, h.authMW)
	// public-protocol: umami-compat-stats
	e.GET("/api/websites/:website_id/stats", h.Stats, h.authMW)
	// public-protocol: umami-compat-pageviews
	e.GET("/api/websites/:website_id/pageviews", h.Pageviews, h.authMW)
	// public-protocol: umami-compat-metrics
	e.GET("/api/websites/:website_id/metrics", h.Metrics, h.authMW)
	// public-protocol: umami-compat-event-data
	e.GET("/api/websites/:website_id/event-data/events", h.EventDataEvents, h.authMW)
}

func (h *CompatHandler) Me(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	return c.JSON(http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":       principal.ID.String(),
			"role":     principal.Role,
			"authKind": principal.AuthKind,
		},
	})
}

func (h *CompatHandler) ListWebsites(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if !principal.HasScope("websites:read") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	if h.websites == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	pageSize := parseInt32Param(firstNonEmpty(c.QueryParam("pageSize"), c.QueryParam("limit")), 50)
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	page := parseInt32Param(c.QueryParam("page"), 1)
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize

	items, err := h.websites.ListVisibleWebsites(c.Request().Context(), principal.ID, pageSize, offset)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	return c.JSON(http.StatusOK, map[string]any{
		"data":     items,
		"count":    len(items),
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *CompatHandler) Active(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if !principal.HasScope("analytics:read") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.active.Handle(c.Request().Context(), principal.ID, siteID, time.Now().UTC())
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return c.JSON(http.StatusOK, map[string]any{
		"visitors": out.Visitors,
	})
}

func (h *CompatHandler) Stats(c *echo.Context) error {
	principal, siteID, start, end, err := parseCompatQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	res, err := h.overview.Handle(c.Request().Context(), overviewquery.GetOverviewInput{
		PrincipalID:       principal.ID,
		WebsiteID:         siteID,
		ViewerTimezone:    firstNonEmpty(c.QueryParam("timezone"), c.QueryParam("tz")),
		Start:             start,
		End:               end,
		Filters:           parseCompatFilters(c),
		IncludeVisitStats: true,
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return c.JSON(http.StatusOK, map[string]any{
		"pageviews": map[string]any{"value": res.Stats.Pageviews},
		"visitors":  map[string]any{"value": res.Stats.Visitors},
		"visits":    map[string]any{"value": res.Stats.Visits},
		"bounces":   map[string]any{"value": res.Stats.Bounces},
		"totaltime": map[string]any{"value": res.Stats.TotalDurationSec},
	})
}

func (h *CompatHandler) Pageviews(c *echo.Context) error {
	principal, siteID, start, end, err := parseCompatQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	res, err := h.overview.Handle(c.Request().Context(), overviewquery.GetOverviewInput{
		PrincipalID:       principal.ID,
		WebsiteID:         siteID,
		ViewerTimezone:    firstNonEmpty(c.QueryParam("timezone"), c.QueryParam("tz")),
		Start:             start,
		End:               end,
		Filters:           parseCompatFilters(c),
		IncludeVisitStats: false,
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	type xyPoint struct {
		X string `json:"x"`
		Y any    `json:"y"`
	}
	pvs := make([]xyPoint, 0, len(res.Series))
	sess := make([]xyPoint, 0, len(res.Series))
	for _, pt := range res.Series {
		pvs = append(pvs, xyPoint{X: pt.Date, Y: pt.Pageviews})
		sess = append(sess, xyPoint{X: pt.Date, Y: pt.Visitors})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"pageviews": pvs,
		"sessions":  sess,
	})
}

func (h *CompatHandler) Metrics(c *echo.Context) error {
	principal, siteID, start, end, err := parseCompatQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	dim := normalizeCompatDimension(c.QueryParam("type"))
	items, err := h.metrics.Handle(c.Request().Context(), overviewquery.GetMetricsInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Dimension:   dim,
		Start:       start,
		End:         end,
		Filters:     parseCompatFilters(c),
		Limit:       parseInt32Param(c.QueryParam("limit"), 50),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	type compatMetric struct {
		X         string `json:"x"`
		Y         uint64 `json:"y"`
		Pageviews int64  `json:"pageviews"`
	}
	out := make([]compatMetric, 0, len(items))
	for _, item := range items {
		out = append(out, compatMetric{
			X:         item.Value,
			Y:         item.Visitors,
			Pageviews: item.Pageviews,
		})
	}
	return c.JSON(http.StatusOK, out)
}

func (h *CompatHandler) EventDataEvents(c *echo.Context) error {
	if h.eventData == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	principal, siteID, start, end, err := parseCompatQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	res, err := h.eventData.Handle(c.Request().Context(), overviewquery.GetEventDataInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Filters:     parseCompatFilters(c),
		EventName:   firstNonEmpty(c.QueryParam("event"), c.QueryParam("event_name")),
		PropertyKey: firstNonEmpty(c.QueryParam("propertyName"), c.QueryParam("property_key")),
		Limit:       parseInt32Param(c.QueryParam("limit"), 100),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	type compatEventDataRow struct {
		EventName     string `json:"eventName"`
		PropertyName  string `json:"propertyName"`
		PropertyValue string `json:"propertyValue"`
		Total         int64  `json:"total"`
		Visitors      uint64 `json:"visitors"`
	}
	out := make([]compatEventDataRow, 0, len(res.Items))
	for _, row := range res.Items {
		out = append(out, compatEventDataRow{
			EventName:     row.EventName,
			PropertyName:  row.PropertyKey,
			PropertyValue: row.PropertyValue,
			Total:         row.Total,
			Visitors:      row.Visitors,
		})
	}
	return c.JSON(http.StatusOK, out)
}

func parseCompatQuery(c *echo.Context) (auth.Principal, uuid.UUID, time.Time, time.Time, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.HasScope("analytics:read") {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeForbidden, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	now := time.Now().UTC()
	startRaw := firstNonEmpty(c.QueryParam("startAt"), c.QueryParam("start_at"))
	endRaw := firstNonEmpty(c.QueryParam("endAt"), c.QueryParam("end_at"))
	start, err := parseTimeParam(startRaw, now.Add(-7*24*time.Hour).Truncate(time.Hour))
	if err != nil {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	end, err := parseTimeParam(endRaw, now.Truncate(time.Hour).Add(time.Hour))
	if err != nil {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, start, end, nil
}

func parseCompatFilters(c *echo.Context) []overviewdomain.FilterClause {
	out := parseFilters(c)
	aliases := []struct {
		param  string
		column string
	}{
		{"url", "url_path"},
		{"path", "url_path"},
		{"referrer", "referrer_domain"},
		{"event", "event_name"},
	}
	seen := make(map[string]bool, len(out))
	for _, f := range out {
		seen[f.Column] = true
	}
	for _, a := range aliases {
		if seen[a.column] {
			continue
		}
		if v := strings.TrimSpace(c.QueryParam(a.param)); v != "" {
			out = append(out, overviewdomain.FilterClause{Column: a.column, Op: overviewdomain.OpEq, Value: v})
			seen[a.column] = true
		}
	}
	return out
}

func normalizeCompatDimension(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "url", "path", "url_path":
		return "url_path"
	case "referrer", "referrer_domain":
		return "referrer_domain"
	case "event", "event_name":
		return "event_name"
	case "country", "region", "city", "browser", "os", "device", "utm_source":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return strings.TrimSpace(raw)
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
