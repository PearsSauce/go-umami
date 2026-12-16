package http

import (
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	teamcmd "umami-go/internal/iam/team/application/command"
	teamquery "umami-go/internal/iam/team/application/query"
	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/iam/team/{me|admin} 客户面团队协作与平台管理面团队治理端点（四层同形，规范 §2.5、§7.1）。
type Handler struct {
	createTeam    *teamcmd.CreateTeam
	joinTeam      *teamcmd.JoinTeam
	manageMembers *teamcmd.ManageMembers
	rotateCode    *teamcmd.RotateAccessCode
	deleteTeam    *teamcmd.DeleteTeam
	listTeams     *teamquery.ListMyTeams
	listMembers   *teamquery.ListTeamMembers
	authMW        echo.MiddlewareFunc
}

func NewHandler(
	createTeam *teamcmd.CreateTeam,
	joinTeam *teamcmd.JoinTeam,
	manageMembers *teamcmd.ManageMembers,
	rotateCode *teamcmd.RotateAccessCode,
	listTeams *teamquery.ListMyTeams,
	listMembers *teamquery.ListTeamMembers,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		createTeam:    createTeam,
		joinTeam:      joinTeam,
		manageMembers: manageMembers,
		rotateCode:    rotateCode,
		listTeams:     listTeams,
		listMembers:   listMembers,
		authMW:        authMW,
	}
}

// WithDeleteTeam 挂载团队解散写用例（解散前自动将团队内站点回退至各自创建者名下）。
func (h *Handler) WithDeleteTeam(del *teamcmd.DeleteTeam) *Handler {
	h.deleteTeam = del
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.iam.team.read
	e.GET("/v1/iam/team/me", h.ListTeams, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me", h.CreateTeam, h.authMW)
	// perm: me.iam.team.write
	e.DELETE("/v1/iam/team/me/:team_id", h.DeleteTeam, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/memberships", h.JoinTeam, h.authMW)
	// perm: me.iam.team.read
	e.GET("/v1/iam/team/me/:team_id/members", h.ListMembers, h.authMW)
	// perm: me.iam.team.read
	e.GET("/v1/iam/team/me/:team_id/websites", h.ListTeamWebsites, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/:team_id/members", h.AddMember, h.authMW)
	// perm: me.iam.team.write
	e.PATCH("/v1/iam/team/me/:team_id/members/:user_id", h.UpdateMemberRole, h.authMW)
	// perm: me.iam.team.write
	e.DELETE("/v1/iam/team/me/:team_id/members/:user_id", h.RemoveMember, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/:team_id/access-code", h.RotateAccessCode, h.authMW)

	// 管理面：平台管理员全站团队台账与治理动作（面分离，仅交互式 admin 会话可调用）。
	// perm: iam.team.read
	e.GET("/v1/iam/team/admin", h.AdminListTeams, h.authMW)
	// perm: iam.team.read
	e.GET("/v1/iam/team/admin/:team_id/members", h.AdminListMembers, h.authMW)
	// perm: iam.team.read
	e.GET("/v1/iam/team/admin/:team_id/websites", h.AdminListTeamWebsites, h.authMW)
	// perm: iam.team.write
	e.POST("/v1/iam/team/admin/:team_id/members", h.AdminAddMember, h.authMW)
	// perm: iam.team.write
	e.PATCH("/v1/iam/team/admin/:team_id/members/:user_id", h.AdminUpdateMemberRole, h.authMW)
	// perm: iam.team.write
	e.DELETE("/v1/iam/team/admin/:team_id/members/:user_id", h.AdminRemoveMember, h.authMW)
	// perm: iam.team.write
	e.POST("/v1/iam/team/admin/:team_id/access-code", h.AdminRotateAccessCode, h.authMW)
	// perm: iam.team.write
	e.DELETE("/v1/iam/team/admin/:team_id", h.AdminDeleteTeam, h.authMW)
}

type createTeamReq struct {
	Name string `json:"name"`
}

type joinTeamReq struct {
	AccessCode string `json:"access_code"`
}

type addMemberReq struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

type updateMemberRoleReq struct {
	Role string `json:"role"`
}

func (h *Handler) ListTeams(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if !principal.HasScope("teams:read") {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	items, err := h.listTeams.Handle(c.Request().Context(), principal.ID)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) CreateTeam(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	var req createTeamReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.createTeam.Handle(c.Request().Context(), teamcmd.CreateTeamInput{
		ActorID: principal.ID,
		Name:    req.Name,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) JoinTeam(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	var req joinTeamReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.joinTeam.Handle(c.Request().Context(), teamcmd.JoinTeamInput{
		ActorID:    principal.ID,
		AccessCode: req.AccessCode,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) ListMembers(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	items, err := h.listMembers.Handle(c.Request().Context(), principal.ID, teamID)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) AddMember(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req addMemberReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.manageMembers.AddByUsername(c.Request().Context(), teamcmd.AddMemberInput{
		ActorID:  principal.ID,
		TeamID:   teamID,
		Username: req.Username,
		Role:     req.Role,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) UpdateMemberRole(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	targetUserID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateMemberRoleReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.manageMembers.UpdateRole(c.Request().Context(), teamcmd.UpdateMemberRoleInput{
		ActorID:      principal.ID,
		TeamID:       teamID,
		TargetUserID: targetUserID,
		Role:         req.Role,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) RemoveMember(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	targetUserID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manageMembers.Remove(c.Request().Context(), teamcmd.RemoveMemberInput{
		ActorID:      principal.ID,
		TeamID:       teamID,
		TargetUserID: targetUserID,
	}); err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) RotateAccessCode(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.rotateCode.Handle(c.Request().Context(), teamcmd.RotateAccessCodeInput{
		ActorID: principal.ID,
		TeamID:  teamID,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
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

func (h *Handler) ListTeamWebsites(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	items, err := h.listMembers.HandleWebsites(c.Request().Context(), principal.ID, teamID, false)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) DeleteTeam(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	if strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")) != "me.iam.team.write" {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "解散团队需携带请求头 X-Umami-Confirm: me.iam.team.write", nil))
	}
	if h.deleteTeam == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.deleteTeam.Handle(c.Request().Context(), teamcmd.DeleteTeamInput{
		ActorID: principal.ID,
		TeamID:  teamID,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) AdminListTeams(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	limit := int32(100)
	if raw := strings.TrimSpace(c.QueryParam("limit")); raw != "" {
		if n, convErr := strconv.Atoi(raw); convErr == nil && n > 0 {
			limit = int32(n)
		}
	}
	offset := int32(0)
	if raw := strings.TrimSpace(c.QueryParam("offset")); raw != "" {
		if n, convErr := strconv.Atoi(raw); convErr == nil && n >= 0 {
			offset = int32(n)
		}
	}
	res, err := h.listTeams.HandleAdminAll(c.Request().Context(), principal.ID, limit, offset)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, res)
}

func (h *Handler) AdminListMembers(c *echo.Context) error {
	if _, err := requireInteractiveAdmin(c); err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	items, err := h.listMembers.HandleAdmin(c.Request().Context(), teamID)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) AdminListTeamWebsites(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	items, err := h.listMembers.HandleWebsites(c.Request().Context(), principal.ID, teamID, true)
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) AdminAddMember(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req addMemberReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.manageMembers.AddByUsername(c.Request().Context(), teamcmd.AddMemberInput{
		ActorID:  principal.ID,
		TeamID:   teamID,
		Username: req.Username,
		Role:     req.Role,
		AsAdmin:  true,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) AdminUpdateMemberRole(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	targetUserID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateMemberRoleReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	out, err := h.manageMembers.UpdateRole(c.Request().Context(), teamcmd.UpdateMemberRoleInput{
		ActorID:      principal.ID,
		TeamID:       teamID,
		TargetUserID: targetUserID,
		Role:         req.Role,
		AsAdmin:      true,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) AdminRemoveMember(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	targetUserID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manageMembers.Remove(c.Request().Context(), teamcmd.RemoveMemberInput{
		ActorID:      principal.ID,
		TeamID:       teamID,
		TargetUserID: targetUserID,
		AsAdmin:      true,
	}); err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) AdminRotateAccessCode(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.rotateCode.Handle(c.Request().Context(), teamcmd.RotateAccessCodeInput{
		ActorID: principal.ID,
		TeamID:  teamID,
		AsAdmin: true,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func (h *Handler) AdminDeleteTeam(c *echo.Context) error {
	principal, err := requireInteractiveAdmin(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	if strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")) != "iam.team.write" {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "管理员解散团队需携带请求头 X-Umami-Confirm: iam.team.write", nil))
	}
	if h.deleteTeam == nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	teamID, err := uuid.Parse(c.Param("team_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	out, err := h.deleteTeam.Handle(c.Request().Context(), teamcmd.DeleteTeamInput{
		ActorID: principal.ID,
		TeamID:  teamID,
		AsAdmin: true,
	})
	if err != nil {
		return response.FailErr(c, mapTeamError(err))
	}
	return response.Success(c, out)
}

func mapTeamError(err error) error {
	switch {
	case errors.Is(err, teamdomain.ErrInvalidTeamName),
		errors.Is(err, teamdomain.ErrInvalidTeamRole),
		errors.Is(err, teamdomain.ErrInvalidAccessCode):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, teamdomain.ErrTeamForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, teamdomain.ErrTeamNotFound),
		errors.Is(err, teamdomain.ErrMemberNotFound),
		errors.Is(err, teamdomain.ErrTargetUserNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, teamdomain.ErrMemberAlreadyExists):
		return apperr.WithMessage(apperr.CodeConflict, "该用户已是团队成员", err)
	case errors.Is(err, teamdomain.ErrLastOwnerProtected):
		return apperr.WithMessage(apperr.CodeConflict, "团队至少需保留一名所有者，无法降级或移出最后一位所有者", err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
