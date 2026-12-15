package http

import (
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	usercmd "umami-go/internal/iam/user/application/command"
	userquery "umami-go/internal/iam/user/application/query"
	userdomain "umami-go/internal/iam/user/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/iam/user/me（客户面）与 /v1/iam/user/admin（管理面）端点（四层同形，规范 §2.5）。
type Handler struct {
	manage *usercmd.ManageUsers
	query  *userquery.QueryUsers
	authMW echo.MiddlewareFunc
}

func NewHandler(manage *usercmd.ManageUsers, query *userquery.QueryUsers, authMW echo.MiddlewareFunc) *Handler {
	return &Handler{manage: manage, query: query, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.iam.user.read
	e.GET("/v1/iam/user/me", h.GetMe, h.authMW)
	// perm: me.iam.user.write
	e.PATCH("/v1/iam/user/me/password", h.ChangeMyPassword, h.authMW)
	// perm: me.iam.user.write
	e.DELETE("/v1/iam/user/me/identities/:provider", h.UnlinkMyIdentity, h.authMW)
	// perm: iam.user.read
	e.GET("/v1/iam/user/admin", h.ListUsers, h.authMW)
	// perm: iam.user.write
	e.POST("/v1/iam/user/admin", h.CreateUser, h.authMW)
	// perm: iam.user.write
	e.PATCH("/v1/iam/user/admin/:id", h.UpdateUser, h.authMW)
	// perm: iam.user.write
	e.DELETE("/v1/iam/user/admin/:id", h.DeleteUser, h.authMW)
}

func (h *Handler) GetMe(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	profile, err := h.query.GetProfile(c.Request().Context(), principal.ID)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, profile)
}

type changePasswordReq struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *Handler) ChangeMyPassword(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	var req changePasswordReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if req.CurrentPassword == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "current_password"})
	}
	if req.NewPassword == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "new_password"})
	}
	if err := h.manage.ChangeOwnPassword(c.Request().Context(), usercmd.ChangeOwnPasswordInput{
		UserID:          principal.ID,
		SessionNo:       principal.SessionNo,
		CurrentPassword: req.CurrentPassword,
		NewPassword:     req.NewPassword,
	}); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) UnlinkMyIdentity(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	provider := strings.TrimSpace(c.Param("provider"))
	if err := h.manage.UnlinkIdentity(c.Request().Context(), principal.ID, provider); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) ListUsers(c *echo.Context) error {
	if _, err := requireAdminPrincipal(c); err != nil {
		return response.FailErr(c, err)
	}
	limit := parseInt32(c.QueryParam("limit"), 50)
	offset := parseInt32(c.QueryParam("offset"), 0)
	out, err := h.query.ListUsers(c.Request().Context(), userquery.ListUsersInput{
		Search: c.QueryParam("q"),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, out)
}

type createUserReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (h *Handler) CreateUser(c *echo.Context) error {
	if _, err := requireAdminPrincipal(c); err != nil {
		return response.FailErr(c, err)
	}
	var req createUserReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	created, err := h.manage.CreateUser(c.Request().Context(), usercmd.CreateUserInput{
		Username: req.Username,
		Password: req.Password,
		Role:     req.Role,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, created)
}

type updateUserReq struct {
	Role     *string `json:"role"`
	Disabled *bool   `json:"disabled"`
	Password *string `json:"password"`
}

func (h *Handler) UpdateUser(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	targetID, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateUserReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	updated, err := h.manage.UpdateUser(c.Request().Context(), usercmd.UpdateUserInput{
		ActorID:     principal.ID,
		TargetID:    targetID,
		Role:        req.Role,
		Disabled:    req.Disabled,
		NewPassword: req.Password,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, updated)
}

func (h *Handler) DeleteUser(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	targetID, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manage.DeleteUser(c.Request().Context(), principal.ID, targetID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func requireAdminPrincipal(c *echo.Context) (auth.Principal, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if principal.AuthKind == "apikey" || principal.Role != userdomain.RoleAdmin {
		return auth.Principal{}, apperr.New(apperr.CodeForbidden, userdomain.ErrAdminRequired)
	}
	return principal, nil
}

func parseInt32(raw string, fallback int32) int32 {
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

func mapError(err error) error {
	switch {
	case errors.Is(err, userdomain.ErrAdminRequired):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, userdomain.ErrUserNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, userdomain.ErrUsernameConflict):
		return apperr.WithMessage(apperr.CodeConflict, "用户名已被占用，请更换后重试", err)
	case errors.Is(err, userdomain.ErrUserHasResources):
		return apperr.WithMessage(apperr.CodeConflict, "该账号名下仍有短链或看板等关联资产，请先停用账号或清理资产后再删除", err)
	case errors.Is(err, userdomain.ErrInvalidUsername):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "用户名需为 3 至 64 位字母、数字或 ._@- 字符且以字母或数字开头", err)
	case errors.Is(err, userdomain.ErrInvalidRole):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "无效的角色类型，仅支持 admin、user 或 view-only", err)
	case errors.Is(err, userdomain.ErrInvalidPassword):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "口令长度需在 8 至 128 个字符之间", err)
	case errors.Is(err, userdomain.ErrCurrentPasswordWrong):
		// 已登录态复用登录内核码，强制经 DemoteLoginGrade 降级为 400（规范 §6.4），避免触发前端误登出。
		return apperr.DemoteLoginGrade(apperr.WithMessage(apperr.CodeLoginFailed, "当前口令不正确，请核对后重试", err))
	case errors.Is(err, userdomain.ErrPasswordNotSet):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "当前账号未配置本地口令，请前往统一身份认证平台管理密码", err)
	case errors.Is(err, userdomain.ErrIdentityNotFound):
		return apperr.WithMessage(apperr.CodeNotFound, "未找到对应的外部身份绑定记录", err)
	case errors.Is(err, userdomain.ErrIdentityAlreadyLinked):
		return apperr.WithMessage(apperr.CodeConflict, "该外部身份账号已绑定其他用户，请勿重复绑定", err)
	case errors.Is(err, userdomain.ErrCannotUnlinkLastAuth):
		return apperr.WithMessage(apperr.CodeConflict, "当前账号未启用本地口令或系统已关闭本地登录，禁止解绑唯一登录方式", err)
	case errors.Is(err, userdomain.ErrCannotModifySelf):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "禁止停用、降级或删除当前登录管理员自身账号", err)
	case errors.Is(err, userdomain.ErrLastActiveAdmin):
		return apperr.WithMessage(apperr.CodeConflict, "系统必须至少保留一名启用的管理员账号", err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
