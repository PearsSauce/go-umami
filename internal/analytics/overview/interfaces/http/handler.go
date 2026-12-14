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
	overview *overviewquery.GetOverview
	active   *overviewquery.GetActive
	authMW   echo.MiddlewareFunc
}

func NewHandler(overview *overviewquery.GetOverview, active *overviewquery.GetActive, authMW echo.MiddlewareFunc) *Handler {
	return &Handler{overview: overview, active: active, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/stats", h.Stats, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/timeseries", h.TimeSeries, h.authMW)
	// perm: me.analytics.overview.read
	e.GET("/v1/analytics/overview/me/:website_id/active", h.Active, h.authMW)
}

func (h *Handler) Stats(c *echo.Context) error {
	res, err := h.executeOverview(c)
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, res.Stats)
}

func (h *Handler) TimeSeries(c *echo.Context) error {
	res, err := h.executeOverview(c)
	if err != nil {
		return response.FailErr(c, mapOverviewError(err))
	}
	return response.Success(c, map[string]any{
		"website_id": res.Stats.WebsiteID,
		"timezone":   res.Stats.Timezone,
		"route_used": res.Stats.RouteUsed,
		"series":     res.Series,
	})
}

func (h *Handler) Active(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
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

func (h *Handler) executeOverview(c *echo.Context) (overviewdomain.OverviewResult, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return overviewdomain.OverviewResult{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return overviewdomain.OverviewResult{}, apperr.New(apperr.CodeInvalidRequest, err)
	}

	now := time.Now().UTC()
	start, err := parseTimeParam(c.QueryParam("start_at"), now.Add(-24*time.Hour).Truncate(time.Hour))
	if err != nil {
		return overviewdomain.OverviewResult{}, apperr.New(apperr.CodeInvalidRequest, err)
	}
	end, err := parseTimeParam(c.QueryParam("end_at"), now.Truncate(time.Hour).Add(time.Hour))
	if err != nil {
		return overviewdomain.OverviewResult{}, apperr.New(apperr.CodeInvalidRequest, err)
	}

	filters := parseFilters(c)
	return h.overview.Handle(c.Request().Context(), overviewquery.GetOverviewInput{
		PrincipalID:    principal.ID,
		WebsiteID:      siteID,
		ViewerTimezone: c.QueryParam("tz"),
		Start:          start,
		End:            end,
		Filters:        filters,
	})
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
	eqKeys := []string{"url_path", "referrer_domain", "country", "browser", "os", "device", "utm_source", "event_name"}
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
