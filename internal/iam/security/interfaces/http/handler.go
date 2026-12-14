package http

import (
	"errors"
	"strings"

	"github.com/labstack/echo/v5"

	seccmd "umami-go/internal/iam/security/application/command"
	secquery "umami-go/internal/iam/security/application/query"
	secdomain "umami-go/internal/iam/security/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/iam/security/me 2FA 与 Step-Up 客户面安全端点（四层同形，规范 §2.5 & §9.1）。
type Handler struct {
	manage *seccmd.Manage2FA
	status *secquery.SecurityStatusQuery
	authMW echo.MiddlewareFunc
}

func NewHandler(
	manage *seccmd.Manage2FA,
	status *secquery.SecurityStatusQuery,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{manage: manage, status: status, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.iam.security.read
	e.GET("/v1/iam/security/me/2fa/status", h.GetStatus, h.authMW)
	// perm: me.iam.security.write
	e.POST("/v1/iam/security/me/2fa/enroll", h.EnrollTOTP, h.authMW)
	// perm: me.iam.security.write
	e.POST("/v1/iam/security/me/2fa/enable", h.EnableTOTP, h.authMW)
	// perm: me.iam.security.write
	e.POST("/v1/iam/security/me/2fa/disable", h.DisableTOTP, h.authMW)
	// perm: me.iam.security.write
	e.POST("/v1/iam/security/me/2fa/verify", h.VerifyFactor, h.authMW)
	// perm: me.iam.security.write
	e.POST("/v1/iam/security/me/step-up", h.IssueStepUp, h.authMW)
}

func (h *Handler) GetStatus(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	res, err := h.status.HandleGetStatus(c.Request().Context(), principal.ID)
	if err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, res)
}

type enrollTOTPReq struct {
	Account string `json:"account"`
}

func (h *Handler) EnrollTOTP(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req enrollTOTPReq
	_ = c.Bind(&req)
	account := strings.TrimSpace(req.Account)
	if account == "" {
		account = principal.ID.String()[:8]
	}
	res, err := h.manage.HandleEnrollTOTP(c.Request().Context(), principal.ID, account)
	if err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, res)
}

type totpCodeReq struct {
	Code string `json:"code"`
}

func (h *Handler) EnableTOTP(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req totpCodeReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	res, err := h.manage.HandleEnableTOTP(c.Request().Context(), principal.ID, req.Code)
	if err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, res)
}

func (h *Handler) DisableTOTP(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	if strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")) != "me.iam.security.write" {
		return response.FailErr(c, apperr.WithMessage(
			apperr.CodeInvalidRequest,
			"停用 2FA 需在请求头携带 X-Umami-Confirm: me.iam.security.write",
			nil,
		))
	}
	rawTicket := strings.TrimSpace(c.Request().Header.Get("X-Umami-Step-Up"))
	if err := h.manage.HandleDisableTOTP(c.Request().Context(), principal.ID, rawTicket); err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, map[string]any{"enabled": false})
}

type verifyFactorReq struct {
	Method string `json:"method"`
	Code   string `json:"code"`
}

func (h *Handler) VerifyFactor(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req verifyFactorReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	method, err := h.manage.HandleVerifyFactor(c.Request().Context(), principal.ID, req.Method, req.Code)
	if err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, map[string]any{"verified": true, "method": method})
}

type issueStepUpReq struct {
	Scene  string `json:"scene"`
	Method string `json:"method"`
	Code   string `json:"code"`
}

func (h *Handler) IssueStepUp(c *echo.Context) error {
	principal, err := requireInteractivePrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req issueStepUpReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	ticket, err := h.manage.HandleIssueStepUp(c.Request().Context(), principal.ID, req.Scene, req.Method, req.Code)
	if err != nil {
		return response.FailErr(c, mapSecurityError(err))
	}
	return response.Success(c, ticket)
}

func requireInteractivePrincipal(c *echo.Context) (auth.Principal, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if principal.AuthKind == "apikey" {
		return auth.Principal{}, apperr.New(apperr.CodeForbidden, secdomain.ErrAPIKeyForbidden)
	}
	return principal, nil
}

// mapSecurityError 强制对已登录链路复用的 401 级内核码执行 DemoteLoginGrade（降级为 400），
// 防止二次验证输错验证码触发前端整页登出（规范 §6.4、红线 #5）。
func mapSecurityError(err error) error {
	switch {
	case errors.Is(err, secdomain.ErrAPIKeyForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, secdomain.ErrTOTPAlreadyEnabled):
		return apperr.WithMessage(apperr.CodeConflict, "当前账号已启用双因素认证", err)
	case errors.Is(err, secdomain.ErrTOTPNotEnrolled), errors.Is(err, secdomain.ErrTOTPNotEnabled):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "当前账号尚未完成 TOTP 绑定或激活", err)
	case errors.Is(err, secdomain.ErrInvalidTOTPFormat):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "TOTP 验证码必须为 6 位数字（请勿在此输入恢复码）", err)
	case errors.Is(err, secdomain.ErrPasswordNotAllowedForStepUp):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "高危操作二次确认不支持使用登录口令，请使用 TOTP 或恢复码", err)
	case errors.Is(err, secdomain.ErrUnsupportedStepUpMethod), errors.Is(err, secdomain.ErrInvalidScene):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, secdomain.ErrSecondFactorFailed):
		return apperr.DemoteLoginGrade(apperr.New(apperr.CodeSecondFactorFailed, err))
	case errors.Is(err, secdomain.ErrStepUpTicketInvalid):
		return apperr.DemoteLoginGrade(apperr.New(apperr.CodeChallengeExpired, err))
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
