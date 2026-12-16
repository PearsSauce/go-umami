package http

import (
	"errors"
	"strconv"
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

// Handler 注册 /v1/analytics/overview/me 客户面分析端点（四层同形，统计统一 /stats，规范 §7.1、§7.2）。
type Handler struct {
	overview       *overviewquery.GetOverview
	lifetime       *overviewquery.GetLifetime
	active         *overviewquery.GetActive
	metrics        *overviewquery.GetMetrics
	sessions       *overviewquery.ListSessions
	events         *overviewquery.ListEvents
	eventData      *overviewquery.GetEventData
	sharedOverview *overviewquery.GetSharedOverview
	sharedTotals   *overviewquery.GetSharedTotals
	authMW         echo.MiddlewareFunc
}

func NewHandler(
	overview *overviewquery.GetOverview,
	active *overviewquery.GetActive,
	metrics *overviewquery.GetMetrics,
	sessions *overviewquery.ListSessions,
	events *overviewquery.ListEvents,
	sharedOverview *overviewquery.GetSharedOverview,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		overview:       overview,
		active:         active,
		metrics:        metrics,
		sessions:       sessions,
		events:         events,
		sharedOverview: sharedOverview,
		authMW:         authMW,
	}
}

// WithEventData 挂载自定义事件 JSONB 属性聚合读用例。
func (h *Handler) WithEventData(eventData *overviewquery.GetEventData) *Handler {
	h.eventData = eventData
	return h
}

// WithLifetime 挂载站点永久总计与公开轻量总 PV/UV 读用例。
func (h *Handler) WithLifetime(lifetime *overviewquery.GetLifetime, sharedTotals *overviewquery.GetSharedTotals) *Handler {
	h.lifetime = lifetime
	h.sharedTotals = sharedTotals
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/stats", h.Stats, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/timeseries", h.TimeSeries, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/lifetime", h.Lifetime, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/active", h.Active, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/metrics", h.Metrics, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/sessions", h.Sessions, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/events", h.Events, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/event-data", h.EventData, h.authMW)
	// public-protocol: share-overview
	e.GET("/api/share/:slug/overview", h.SharedOverview)
	// public-protocol: share-totals
	e.GET("/api/share/:slug/totals", h.SharedTotals)
}

func (h *Handler) Stats(c *echo.Context) error {
	res, err := h.executeOverview(c, true)
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, res.Stats)
}

func (h *Handler) TimeSeries(c *echo.Context) error {
	res, err := h.executeOverview(c, false)
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, map[string]any{
		"website_id":  res.Stats.WebsiteID,
		"timezone":    res.Stats.Timezone,
		"route_used":  res.Stats.RouteUsed,
		"granularity": res.Granularity,
		"series":      res.Series,
	})
}

func (h *Handler) Lifetime(c *echo.Context) error {
	if h.lifetime == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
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
	out, err := h.lifetime.Handle(c.Request().Context(), principal.ID, siteID)
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) Active(c *echo.Context) error {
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
	return response.Success(c, out)
}

func (h *Handler) Metrics(c *echo.Context) error {
	principal, siteID, start, end, err := parseCommonQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	dim := strings.TrimSpace(c.QueryParam("type"))
	if dim == "" {
		dim = "url_path"
	}
	items, err := h.metrics.Handle(c.Request().Context(), overviewquery.GetMetricsInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Dimension:   dim,
		Start:       start,
		End:         end,
		Filters:     parseFilters(c),
		Limit:       parseInt32Param(c.QueryParam("limit"), 20),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, map[string]any{
		"website_id": siteID,
		"dimension":  dim,
		"items":      items,
	})
}

func (h *Handler) Sessions(c *echo.Context) error {
	principal, siteID, start, end, err := parseCommonQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	page, err := h.sessions.Handle(c.Request().Context(), overviewquery.ListDetailsInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Filters:     parseFilters(c),
		Search:      strings.TrimSpace(c.QueryParam("q")),
		Limit:       parseInt32Param(c.QueryParam("limit"), 25),
		Offset:      parseInt32Param(c.QueryParam("offset"), 0),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, map[string]any{
		"website_id": siteID,
		"total":      page.Total,
		"items":      page.Items,
	})
}

func (h *Handler) Events(c *echo.Context) error {
	principal, siteID, start, end, err := parseCommonQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var visitPtr *uuid.UUID
	if rawVisit := strings.TrimSpace(c.QueryParam("visit_id")); rawVisit != "" {
		parsed, parseErr := uuid.Parse(rawVisit)
		if parseErr != nil {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, parseErr))
		}
		visitPtr = &parsed
	}
	eventType := int16(0)
	if rawET := strings.TrimSpace(c.QueryParam("event_type")); rawET != "" {
		switch rawET {
		case "1":
			eventType = 1
		case "2":
			eventType = 2
		default:
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, nil))
		}
	}
	page, err := h.events.Handle(c.Request().Context(), overviewquery.ListDetailsInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Filters:     parseFilters(c),
		Search:      strings.TrimSpace(c.QueryParam("q")),
		EventType:   eventType,
		VisitID:     visitPtr,
		Limit:       parseInt32Param(c.QueryParam("limit"), 25),
		Offset:      parseInt32Param(c.QueryParam("offset"), 0),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, map[string]any{
		"website_id": siteID,
		"total":      page.Total,
		"items":      page.Items,
	})
}

func (h *Handler) EventData(c *echo.Context) error {
	if h.eventData == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	principal, siteID, start, end, err := parseCommonQuery(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	out, err := h.eventData.Handle(c.Request().Context(), overviewquery.GetEventDataInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Filters:     parseFilters(c),
		EventName:   strings.TrimSpace(c.QueryParam("event_name")),
		PropertyKey: strings.TrimSpace(c.QueryParam("property_key")),
		Limit:       parseInt32Param(c.QueryParam("limit"), 100),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) SharedOverview(c *echo.Context) error {
	now := time.Now().UTC()
	allTime := isAllTimeRangeParam(c.QueryParam("range"))
	start, err := parseTimeParam(c.QueryParam("start_at"), now.Add(-7*24*time.Hour).Truncate(time.Hour))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	end, err := parseTimeParam(c.QueryParam("end_at"), now.Truncate(time.Hour).Add(time.Hour))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.sharedOverview.Handle(c.Request().Context(), overviewquery.GetSharedOverviewInput{
		ShareID:        c.Param("slug"),
		ViewerTimezone: c.QueryParam("tz"),
		Start:          start,
		End:            end,
		AllTime:        allTime,
		Now:            now,
		Filters:        parsePublicGeoFilters(c),
	})
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) SharedTotals(c *echo.Context) error {
	if h.sharedTotals == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	out, err := h.sharedTotals.Handle(c.Request().Context(), c.Param("slug"), time.Now().UTC())
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) executeOverview(c *echo.Context, includeVisitStats bool) (overviewdomain.OverviewResult, error) {
	principal, siteID, start, end, err := parseCommonQuery(c)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	return h.overview.Handle(c.Request().Context(), overviewquery.GetOverviewInput{
		PrincipalID:       principal.ID,
		WebsiteID:         siteID,
		ViewerTimezone:    c.QueryParam("tz"),
		Start:             start,
		End:               end,
		AllTime:           isAllTimeRangeParam(c.QueryParam("range")),
		Filters:           parseFilters(c),
		IncludeVisitStats: includeVisitStats,
	})
}

func isAllTimeRangeParam(raw string) bool {
	v := strings.ToLower(strings.TrimSpace(raw))
	return v == "all" || v == "all_time"
}

func parseCommonQuery(c *echo.Context) (auth.Principal, uuid.UUID, time.Time, time.Time, error) {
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
	if isAllTimeRangeParam(c.QueryParam("range")) {
		return principal, siteID, time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), now.Truncate(time.Hour).Add(time.Hour), nil
	}
	start, err := parseTimeParam(c.QueryParam("start_at"), now.Add(-7*24*time.Hour).Truncate(time.Hour))
	if err != nil {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	end, err := parseTimeParam(c.QueryParam("end_at"), now.Truncate(time.Hour).Add(time.Hour))
	if err != nil {
		return auth.Principal{}, uuid.Nil, time.Time{}, time.Time{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, start, end, nil
}

func parseInt32Param(raw string, fallback int32) int32 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return fallback
	}
	return int32(n)
}

func parseTimeParam(raw string, fallback time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC(), nil
	}
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, err
	}
	return ts.UTC(), nil
}

func parseFilters(c *echo.Context) []overviewdomain.FilterClause {
	eqKeys := []string{"url_path", "referrer_domain", "country", "region", "city", "browser", "os", "device", "utm_source", "event_name"}
	var out []overviewdomain.FilterClause
	for _, k := range eqKeys {
		if v := strings.TrimSpace(c.QueryParam(k)); v != "" {
			out = append(out, overviewdomain.FilterClause{Column: k, Op: overviewdomain.OpEq, Value: v})
		}
	}
	if v := strings.TrimSpace(c.QueryParam("referrer_neq")); v != "" {
		out = append(out, overviewdomain.FilterClause{Column: "referrer_domain", Op: overviewdomain.OpNeq, Value: v})
	}
	if v := strings.TrimSpace(c.QueryParam("url_regex")); v != "" {
		out = append(out, overviewdomain.FilterClause{Column: "url_path", Op: overviewdomain.OpRegex, Value: v})
	}
	return out
}

func parsePublicGeoFilters(c *echo.Context) []overviewdomain.FilterClause {
	keys := []string{"country", "region", "city"}
	var out []overviewdomain.FilterClause
	for _, k := range keys {
		if v := strings.TrimSpace(c.QueryParam(k)); v != "" {
			out = append(out, overviewdomain.FilterClause{Column: k, Op: overviewdomain.OpEq, Value: v})
		}
	}
	return out
}

func mapOverviewError(err error) error {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return appErr
	}
	switch {
	case errors.Is(err, overviewdomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, overviewdomain.ErrWebsiteNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, overviewdomain.ErrInvalidTimezone):
		return apperr.New(apperr.CodeInvalidTimezone, err)
	case errors.Is(err, overviewdomain.ErrUnsupportedFilter):
		return apperr.New(apperr.CodeFilterUnsupported, err)
	case errors.Is(err, overviewdomain.ErrInvalidTimeRange):
		return apperr.New(apperr.CodeInvalidRequest, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
