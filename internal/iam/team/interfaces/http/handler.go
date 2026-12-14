package http

import (
	"errors"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	teamcmd "umami-go/internal/iam/team/application/command"
	teamquery "umami-go/internal/iam/team/application/query"
	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/iam/team/me 客户面团队协作与多角色 RBAC 端点（四层同形，规范 §2.5、§7.1）。
type Handler struct {
	createTeam    *teamcmd.CreateTeam
	joinTeam      *teamcmd.JoinTeam
	manageMembers *teamcmd.ManageMembers
	rotateCode    *teamcmd.RotateAccessCode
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

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.iam.team.read
	e.GET("/v1/iam/team/me", h.ListTeams, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me", h.CreateTeam, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/memberships", h.JoinTeam, h.authMW)
	// perm: me.iam.team.read
	e.GET("/v1/iam/team/me/:team_id/members", h.ListMembers, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/:team_id/members", h.AddMember, h.authMW)
	// perm: me.iam.team.write
	e.PATCH("/v1/iam/team/me/:team_id/members/:user_id", h.UpdateMemberRole, h.authMW)
	// perm: me.iam.team.write
	e.DELETE("/v1/iam/team/me/:team_id/members/:user_id", h.RemoveMember, h.authMW)
	// perm: me.iam.team.write
	e.POST("/v1/iam/team/me/:team_id/access-code", h.RotateAccessCode, h.authMW)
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
