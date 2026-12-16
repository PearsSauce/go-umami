package http

import (
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/workspace/website/{me|admin} 客户面与管理面端点，四层同形（规范 §2.5、§7.1）。
type Handler struct {
	create      *websitecmd.CreateWebsite
	update      *websitecmd.UpdateWebsite
	remove      *websitecmd.DeleteWebsite
	reset       *websitecmd.ResetWebsite
	transfer    *websitecmd.TransferWebsite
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

// WithTransfer 挂载平台管理员站点过户写用例。
func (h *Handler) WithTransfer(transfer *websitecmd.TransferWebsite) *Handler {
	h.transfer = transfer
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

	// 管理面：平台管理员全站托管站点台账与治理动作（面分离，仅交互式 admin 会话可调用）。
	// perm: workspace.website.read
	e.GET("/v1/workspace/website/admin", h.AdminList, h.authMW)
	// perm: workspace.website.write
	e.PATCH("/v1/workspace/website/admin/:id", h.AdminUpdate, h.authMW)
	// perm: workspace.website.write
	e.PATCH("/v1/workspace/website/admin/:id/transfer", h.AdminTransfer, h.authMW)
	// perm: workspace.website.write
	e.PATCH("/v1/workspace/website/admin/:id/share", h.AdminUpdateShare, h.authMW)
	// perm: workspace.website.write
	e.POST("/v1/workspace/website/admin/:id/reset", h.AdminReset, h.authMW)
	// perm: workspace.website.write
	e.DELETE("/v1/workspace/website/admin/:id", h.AdminDelete, h.authMW)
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

type transferWebsiteReq struct {
	UserID uuid.UUID  `json:"user_id"`
	TeamID *uuid.UUID `json:"team_id"`
}

func requireInteractiveAdmin(c *echo.Context) (auth.Principal, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.IsInteractiveAdmin() {
		return auth.Principal{}, apperr.New(apperr.CodeForbidden, nil)
	}
	return principal, nil
}

func requireAdminConfirmHeader(c *echo.Context) error {
	if strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")) != "workspace.website.write" {
		return apperr.WithMessage(
			apperr.CodeInvalidRequest,
			"执行全站站点高危治理操作需携带请求头 X-Umami-Confirm: workspace.website.write",
			nil,
		)
	}
	return nil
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
	if principal.Role == "view-only" || !principal.HasScope("websites:write") || len(principal.AllowedWebsiteIDs) > 0 {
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
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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

func (h *Handler) AdminList(c *echo.Context) error {
	if _, err := requireInteractiveAdmin(c); err != nil {
		return response.FailErr(c, err)
	}
	limit := int32(200)
	if raw := strings.TrimSpace(c.QueryParam("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = int32(n)
		}
	}
	offset := int32(0)
	if raw := strings.TrimSpace(c.QueryParam("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = int32(n)
		}
	}
	res, err := h.list.HandleAdminAll(c.Request().Context(), limit, offset)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	return response.Success(c, res)
}

func (h *Handler) AdminUpdate(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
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
		AsAdmin:        true,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	slog.Info("admin updated website", "actor_id", principal.ID, "website_id", site.ID)
	return response.Success(c, site)
}

func (h *Handler) AdminTransfer(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	if err := requireAdminConfirmHeader(c); err != nil {
		return response.FailErr(c, err)
	}
	if h.transfer == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req transferWebsiteReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.transfer.Handle(c.Request().Context(), websitecmd.TransferWebsiteInput{
		ActorID:      principal.ID,
		WebsiteID:    siteID,
		TargetUserID: req.UserID,
		TargetTeamID: req.TeamID,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	return response.Success(c, site)
}

func (h *Handler) AdminUpdateShare(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	var req updateShareReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	site, err := h.updateShare.Handle(c.Request().Context(), websitecmd.UpdateShareInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
		Enabled:   req.Enabled,
		AsAdmin:   true,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	slog.Info("admin updated website share", "actor_id", principal.ID, "website_id", site.ID, "enabled", req.Enabled)
	return response.Success(c, site)
}

func (h *Handler) AdminReset(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	if err := requireAdminConfirmHeader(c); err != nil {
		return response.FailErr(c, err)
	}
	if h.reset == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	site, err := h.reset.Handle(c.Request().Context(), websitecmd.ResetWebsiteInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
		AsAdmin:   true,
	})
	if err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	slog.Info("admin reset website data", "actor_id", principal.ID, "website_id", site.ID)
	return response.Success(c, site)
}

func (h *Handler) AdminDelete(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	if err := requireAdminConfirmHeader(c); err != nil {
		return response.FailErr(c, err)
	}
	siteID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if !principal.AllowsWebsite(siteID) {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	if err := h.remove.Handle(c.Request().Context(), websitecmd.DeleteWebsiteInput{
		UserID:    principal.ID,
		WebsiteID: siteID,
		AsAdmin:   true,
	}); err != nil {
		return response.FailErr(c, mapDomainError(err))
	}
	slog.Info("admin deleted website", "actor_id", principal.ID, "website_id", siteID)
	return response.Success(c, map[string]any{"ok": true})
}

func mapDomainError(err error) error {
	switch {
	case errors.Is(err, websitedomain.ErrInvalidTimezone):
		return apperr.New(apperr.CodeInvalidTimezone, err)
	case errors.Is(err, websitedomain.ErrInvalidName),
		errors.Is(err, websitedomain.ErrInvalidDomain),
		errors.Is(err, websitedomain.ErrInvalidTargetUser),
		errors.Is(err, websitedomain.ErrInvalidTargetTeam):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, websitedomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, websitedomain.ErrWebsiteNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
