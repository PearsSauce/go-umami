package http

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	segmentcmd "umami-go/internal/workspace/segment/application/command"
	segmentquery "umami-go/internal/workspace/segment/application/query"
	segmentdomain "umami-go/internal/workspace/segment/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/workspace/segment/me 分段、Cohort 与时间线标注端点（四层同形，规范 §2.5）。
type Handler struct {
	manage *segmentcmd.ManageSegments
	list   *segmentquery.ListSegments
	authMW echo.MiddlewareFunc
}

func NewHandler(manage *segmentcmd.ManageSegments, list *segmentquery.ListSegments, authMW echo.MiddlewareFunc) *Handler {
	return &Handler{manage: manage, list: list, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.workspace.segment.read
	e.GET("/v1/workspace/segment/me/:website_id/segments", h.ListSegments, h.authMW)
	// perm: me.workspace.segment.write
	e.POST("/v1/workspace/segment/me/:website_id/segments", h.CreateSegment, h.authMW)
	// perm: me.workspace.segment.write
	e.DELETE("/v1/workspace/segment/me/:website_id/segments/:id", h.DeleteSegment, h.authMW)
	// perm: me.workspace.segment.read
	e.GET("/v1/workspace/segment/me/:website_id/annotations", h.ListAnnotations, h.authMW)
	// perm: me.workspace.segment.write
	e.POST("/v1/workspace/segment/me/:website_id/annotations", h.CreateAnnotation, h.authMW)
	// perm: me.workspace.segment.write
	e.DELETE("/v1/workspace/segment/me/:website_id/annotations/:id", h.DeleteAnnotation, h.authMW)
}

type createSegmentReq struct {
	Kind       segmentdomain.Kind              `json:"kind"`
	Name       string                          `json:"name"`
	Parameters segmentdomain.SegmentParameters `json:"parameters"`
}

type createAnnotationReq struct {
	EventDate string `json:"event_date"`
	Title     string `json:"title"`
	Note      string `json:"note"`
}

func (h *Handler) ListSegments(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:read")
	if err != nil {
		return response.FailErr(c, err)
	}
	items, err := h.list.HandleSegments(c.Request().Context(), principal.ID, siteID, c.QueryParam("kind"))
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) CreateSegment(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	var req createSegmentReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	seg, err := h.manage.HandleCreateSegment(c.Request().Context(), segmentcmd.CreateSegmentInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		Kind:        req.Kind,
		Name:        req.Name,
		Parameters:  req.Parameters,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, seg)
}

func (h *Handler) DeleteSegment(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	segID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manage.HandleDeleteSegment(c.Request().Context(), principal.ID, siteID, segID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) ListAnnotations(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:read")
	if err != nil {
		return response.FailErr(c, err)
	}
	now := time.Now().UTC()
	startDate := now.AddDate(0, -3, 0)
	endDate := now.AddDate(0, 1, 0)
	if raw := strings.TrimSpace(c.QueryParam("start_date")); raw != "" {
		parsed, pErr := time.Parse("2006-01-02", raw)
		if pErr != nil {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, pErr))
		}
		startDate = parsed.UTC()
	}
	if raw := strings.TrimSpace(c.QueryParam("end_date")); raw != "" {
		parsed, pErr := time.Parse("2006-01-02", raw)
		if pErr != nil {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, pErr))
		}
		endDate = parsed.UTC()
	}
	items, err := h.list.HandleAnnotations(c.Request().Context(), principal.ID, siteID, startDate, endDate)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) CreateAnnotation(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	var req createAnnotationReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	ann, err := h.manage.HandleCreateAnnotation(c.Request().Context(), segmentcmd.CreateAnnotationInput{
		PrincipalID: principal.ID,
		WebsiteID:   siteID,
		EventDate:   req.EventDate,
		Title:       req.Title,
		Note:        req.Note,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, ann)
}

func (h *Handler) DeleteAnnotation(c *echo.Context) error {
	principal, siteID, err := parseScopeAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	annID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manage.HandleDeleteAnnotation(c.Request().Context(), principal.ID, siteID, annID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func parseScopeAuth(c *echo.Context, requiredScope string) (auth.Principal, uuid.UUID, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.HasScope(requiredScope) {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeForbidden, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, segmentdomain.ErrInvalidKind),
		errors.Is(err, segmentdomain.ErrInvalidName),
		errors.Is(err, segmentdomain.ErrInvalidParameters),
		errors.Is(err, segmentdomain.ErrInvalidDate),
		errors.Is(err, segmentdomain.ErrInvalidTitle):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, segmentdomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, segmentdomain.ErrSegmentNotFound),
		errors.Is(err, segmentdomain.ErrAnnotationNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
