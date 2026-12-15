package http

import (
	"errors"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/workspace/website/me 客户面端点，四层同形（规范 §2.5、§7.1）。
type Handler struct {
	create      *websitecmd.CreateWebsite
	update      *websitecmd.UpdateWebsite
	remove      *websitecmd.DeleteWebsite
	reset       *websitecmd.ResetWebsite
	updateShare *websitecmd.UpdateShare
	assignTeam  *websitecmd.AssignTeam
	list        *websitequery.ListWebsites
	authMW      echo.MiddlewareFunc
}

func NewHandler(
	create *websitecmd.CreateWebsite,
	update *websitecmd.UpdateWebsite,
	remove *websitecmd.DeleteWebsite,
	updateShare *websitecmd.UpdateShare,
	assignTeam *websitecmd.AssignTeam,
	list *websitequery.ListWebsites,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		create:      create,
		update:      update,
		remove:      remove,
		updateShare: updateShare,
		assignTeam:  assignTeam,
		list:        list,
		authMW:      authMW,
	}
}

// WithReset 挂载站点统计数据重置写用例。
func (h *Handler) WithReset(reset *websitecmd.ResetWebsite) *Handler {
	h.reset = reset
	return h
}

// RegisterRoutes 在座内完成路由与权限码声明，供 cmd/routecheck 静态核对。
func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.workspace.website.read
	e.GET("/v1/workspace/website/me", h.List, h.authMW)
	// perm: me.workspace.website.write
	e.POST("/v1/workspace/website/me", h.Create, h.authMW)
	// perm: me.workspace.website.write
	e.PATCH("/v1/workspace/website/me/:id", h.Update, h.authMW)
	// perm: me.workspace.website.write
	e.DELETE("/v1/workspace/website/me/:id", h.Delete, h.authMW)
	// perm: me.workspace.website.write
	e.POST("/v1/workspace/website/me/:id/reset", h.Reset, h.authMW)
	// perm: me.workspace.website.write
	e.PATCH("/v1/workspace/website/me/:id/share", h.UpdateShare, h.authMW)
	// perm: me.workspace.website.write
	e.PATCH("/v1/workspace/website/me/:id/team", h.AssignTeam, h.authMW)
}

type createWebsiteReq struct {
	Name           string     `json:"name"`
	Domain         string     `json:"domain"`
	TeamID         *uuid.UUID `json:"team_id"`
	ReportTimezone string     `json:"report_timezone"`
}

type updateWebsiteReq struct {
	Name           *string `json:"name"`
	Domain         *string `json:"domain"`
	ReportTimezone *string `json:"report_timezone"`
}

type updateShareReq struct {
	Enabled bool `json:"enabled"`
}

type assignTeamReq struct {
	TeamID *uuid.UUID `json:"team_id"`
}

func (h *Handler) List(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if !principal.HasScope("websites:read") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	items, err := h.list.Handle(c.Request().Context(), websitequery.ListWebsitesInput{
		UserID: principal.ID,
		Limit:  50,
	})
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) Create(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	var req createWebsiteReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.create.Handle(c.Request().Context(), websitecmd.CreateWebsiteInput{
		UserID:         principal.ID,
		TeamID:         req.TeamID,
		Name:           req.Name,
		Domain:         req.Domain,
		ReportTimezone: req.ReportTimezone,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func (h *Handler) Update(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateWebsiteReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.update.Handle(c.Request().Context(), websitecmd.UpdateWebsiteInput{
		UserID:         principal.ID,
		WebsiteID:      siteID,
		Name:           req.Name,
		Domain:         req.Domain,
		ReportTimezone: req.ReportTimezone,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func (h *Handler) Delete(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.remove.Handle(c.Request().Context(), websitecmd.DeleteWebsiteInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
	}); err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, map[string]any{"ok": true})
}

func (h *Handler) Reset(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	if h.reset == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	site, err := h.reset.Handle(c.Request().Context(), websitecmd.ResetWebsiteInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func (h *Handler) UpdateShare(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateShareReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.updateShare.Handle(c.Request().Context(), websitecmd.UpdateShareInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
		Enabled:   req.Enabled,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func (h *Handler) AssignTeam(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.Role == "view-only" || !principal.HasScope("websites:write") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req assignTeamReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.assignTeam.Handle(c.Request().Context(), websitecmd.AssignTeamInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
		TeamID:    req.TeamID,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func mapDomainError(err error) error {
	switch {
	case errors.Is(err, websitedomain.ErrInvalidTimezone):
		return apperr.New(apperr.CodeInvalidTimezone, err)
	case errors.Is(err, websitedomain.ErrInvalidName), errors.Is(err, websitedomain.ErrInvalidDomain):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, websitedomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, websitedomain.ErrWebsiteNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
