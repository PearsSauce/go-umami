package http

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/analytics/report/me 高级报表端点（四层同形，规范 §2.5、§7.1）。
type Handler struct {
	funnel      *reportquery.RunFunnel
	retention   *reportquery.RunRetention
	attribution *reportquery.RunAttribution
	goals       *reportquery.RunGoals
	journey     *reportquery.RunJourney
	authMW      echo.MiddlewareFunc
}

func NewHandler(
	funnel *reportquery.RunFunnel,
	retention *reportquery.RunRetention,
	attribution *reportquery.RunAttribution,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		funnel:      funnel,
		retention:   retention,
		attribution: attribution,
		authMW:      authMW,
	}
}

// WithGoalsAndJourney 挂载转化目标（Goals）与路径流向（Journey）报表用例。
func (h *Handler) WithGoalsAndJourney(goals *reportquery.RunGoals, journey *reportquery.RunJourney) *Handler {
	h.goals = goals
	h.journey = journey
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.analytics.report.read
	e.POST("/v1/analytics/report/me/:website_id/funnel", h.Funnel, h.authMW)
	// perm: me.analytics.report.read
	e.GET("/v1/analytics/report/me/:website_id/retention", h.Retention, h.authMW)
	// perm: me.analytics.report.read
	e.POST("/v1/analytics/report/me/:website_id/attribution", h.Attribution, h.authMW)
	// perm: me.analytics.report.read
	e.POST("/v1/analytics/report/me/:website_id/goals", h.Goals, h.authMW)
	// perm: me.analytics.report.read
	e.POST("/v1/analytics/report/me/:website_id/journey", h.Journey, h.authMW)
}

type funnelReq struct {
	StartAt       string                    `json:"start_at"`
	EndAt         string                    `json:"end_at"`
	WindowMinutes int                       `json:"window_minutes"`
	Steps         []reportdomain.FunnelStep `json:"steps"`
}

type attributionReq struct {
	StartAt      string                          `json:"start_at"`
	EndAt        string                          `json:"end_at"`
	Model        reportdomain.AttributionModel   `json:"model"`
	Channel      reportdomain.AttributionChannel `json:"channel"`
	GoalType     reportdomain.StepType           `json:"goal_type"`
	GoalValue    string                          `json:"goal_value"`
	LookbackDays int                             `json:"lookback_days"`
}

type goalsReq struct {
	StartAt string                  `json:"start_at"`
	EndAt   string                  `json:"end_at"`
	Goals   []reportdomain.GoalSpec `json:"goals"`
}

type journeyReq struct {
	StartAt   string `json:"start_at"`
	EndAt     string `json:"end_at"`
	Steps     int    `json:"steps"`
	StartPath string `json:"start_path"`
	EndPath   string `json:"end_path"`
	Limit     int    `json:"limit"`
}

func (h *Handler) Funnel(c *echo.Context) error {
	principal, siteID, err := parseAuthAndSite(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req funnelReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	start, end, err := resolveTimeRange(req.StartAt, req.EndAt)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.funnel.Handle(c.Request().Context(), reportquery.RunFunnelInput{
		PrincipalID:   principal.ID,
		WebsiteID:     siteID,
		Start:         start,
		End:           end,
		WindowMinutes: req.WindowMinutes,
		Steps:         req.Steps,
	})
	if err != nil {
		return response.FailErr(c, mapReportError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) Retention(c *echo.Context) error {
	principal, siteID, err := parseAuthAndSite(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	start, end, err := resolveTimeRange(c.QueryParam("start_at"), c.QueryParam("end_at"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	maxDays := 7
	if raw := strings.TrimSpace(c.QueryParam("max_days")); raw != "" {
		if parsed, convErr := strconv.Atoi(raw); convErr == nil {
			maxDays = parsed
		}
	}
	out, err := h.retention.Handle(c.Request().Context(), reportquery.RunRetentionInput{
		PrincipalID:    principal.ID,
		WebsiteID:      siteID,
		ViewerTimezone: strings.TrimSpace(c.QueryParam("tz")),
		Start:          start,
		End:            end,
		MaxDays:        maxDays,
	})
	if err != nil {
		return response.FailErr(c, mapReportError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) Attribution(c *echo.Context) error {
	principal, siteID, err := parseAuthAndSite(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req attributionReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	start, end, err := resolveTimeRange(req.StartAt, req.EndAt)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.attribution.Handle(c.Request().Context(), reportquery.RunAttributionInput{
		PrincipalID:  principal.ID,
		WebsiteID:    siteID,
		Start:        start,
		End:          end,
		Model:        req.Model,
		Channel:      req.Channel,
		GoalType:     req.GoalType,
		GoalValue:    req.GoalValue,
		LookbackDays: req.LookbackDays,
	})
	if err != nil {
		return response.FailErr(c, mapReportError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) Goals(c *echo.Context) error {
	if h.goals == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	principal, siteID, err := parseAuthAndSite(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req goalsReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	start, end, err := resolveTimeRange(req.StartAt, req.EndAt)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.goals.Handle(c.Request().Context(), reportquery.RunGoalsInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Goals:       req.Goals,
	})
	if err != nil {
		return response.FailErr(c, mapReportError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) Journey(c *echo.Context) error {
	if h.journey == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	principal, siteID, err := parseAuthAndSite(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req journeyReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	start, end, err := resolveTimeRange(req.StartAt, req.EndAt)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.journey.Handle(c.Request().Context(), reportquery.RunJourneyInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Start:       start,
		End:         end,
		Steps:       req.Steps,
		StartPath:   req.StartPath,
		EndPath:     req.EndPath,
		Limit:       req.Limit,
	})
	if err != nil {
		return response.FailErr(c, mapReportError(err))
	}
	return response.Success(c, out)
}

func parseAuthAndSite(c *echo.Context) (auth.Principal, uuid.UUID, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.HasScope("analytics:read") {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeForbidden, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, nil
}

func resolveTimeRange(rawStart, rawEnd string) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	start, err := parseTimeParam(rawStart, now.Add(-7*24*time.Hour).Truncate(time.Hour))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := parseTimeParam(rawEnd, now.Truncate(time.Hour).Add(time.Hour))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, end, nil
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

func mapReportError(err error) error {
	switch {
	case errors.Is(err, reportdomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, reportdomain.ErrWebsiteNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, reportdomain.ErrInvalidTimezone):
		return apperr.New(apperr.CodeInvalidTimezone, err)
	case errors.Is(err, reportdomain.ErrInvalidTimeRange),
		errors.Is(err, reportdomain.ErrInvalidReportArg):
		return apperr.New(apperr.CodeInvalidRequest, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
