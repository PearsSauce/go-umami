package http

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	authncmd "umami-go/internal/iam/authn/application/command"
	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

const (
	sessionCookieName   = "umami_access"
	refreshCookieName   = "umami_refresh"
	refreshCookiePath   = "/v1/iam/authn/me"
	accessCookieMaxAge  = 15 * 60
	refreshCookieMaxAge = 7 * 24 * 3600
)

// Handler 注册 /v1/iam/authn/me 认证端点。
type Handler struct {
	login    *authncmd.Login
	register *authncmd.Register
	refresh  *authncmd.Refresh
	logout   *authncmd.Logout
	authMW   echo.MiddlewareFunc
}

func NewHandler(
	login *authncmd.Login,
	refresh *authncmd.Refresh,
	logout *authncmd.Logout,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		login:   login,
		refresh: refresh,
		logout:  logout,
		authMW:  authMW,
	}
}

// WithRegister 挂载受平台策略控制的公开自助注册用例。
func (h *Handler) WithRegister(register *authncmd.Register) *Handler {
	h.register = register
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/login", h.Login)
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/register", h.Register)
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/refresh", h.Refresh)
	// perm: me.iam.authn.logout
	e.POST("/v1/iam/authn/me/logout", h.Logout, h.authMW)
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	ClientID string `json:"client_id"`
}

func (h *Handler) Login(c *echo.Context) error {
	var req loginReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if strings.TrimSpace(req.Username) == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "username"})
	}
	if req.Password == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "password"})
	}

	out, err := h.login.Handle(c.Request().Context(), authncmd.LoginInput{
		Username:  req.Username,
		Password:  req.Password,
		ClientID:  req.ClientID,
		MaskedIP:  maskIP(c.RealIP()),
		UserAgent: c.Request().UserAgent(),
	})
	if err != nil {
		if errors.Is(err, authndomain.ErrInvalidCredentials) {
			return response.FailErr(c, apperr.New(apperr.CodeLoginFailed, err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}

	setHostOnlyAuthCookies(c, out, req.ClientID, c.Request().TLS != nil)
	return response.Success(c, out)
}

func (h *Handler) Register(c *echo.Context) error {
	if h.register == nil {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeForbidden, "当前实例未开放自助注册，请联系管理员创建账号", nil))
	}
	var req loginReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if strings.TrimSpace(req.Username) == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "username"})
	}
	if req.Password == "" {
		return response.FailWithData(c, apperr.New(apperr.CodeMissingField, nil), map[string]string{"field": "password"})
	}
	out, err := h.register.Handle(c.Request().Context(), authncmd.RegisterInput{
		Username: req.Username,
		Password: req.Password,
		ClientID: req.ClientID,
	})
	if err != nil {
		switch {
		case errors.Is(err, authndomain.ErrRegistrationDisabled):
			return response.FailErr(c, apperr.WithMessage(apperr.CodeForbidden, "当前实例未开放自助注册，请联系管理员创建账号", err))
		case errors.Is(err, authndomain.ErrUsernameConflict):
			return response.FailErr(c, apperr.WithMessage(apperr.CodeConflict, "用户名已被占用，请更换后重试", err))
		case errors.Is(err, authndomain.ErrInvalidUsername):
			return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "用户名需为 3 至 64 位字母、数字或 ._@- 字符且以字母或数字开头", err))
		case errors.Is(err, authndomain.ErrInvalidPassword):
			return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "口令长度需在 8 至 128 个字符之间", err))
		default:
			return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
		}
	}
	setHostOnlyAuthCookies(c, out, req.ClientID, c.Request().TLS != nil)
	return response.Success(c, out)
}

type refreshReq struct {
	SessionNo    string `json:"session_no"`
	PrincipalID  string `json:"principal_id"`
	ClientID     string `json:"client_id"`
	Role         string `json:"role"`
	RefreshToken string `json:"refresh_token"`
}

type refreshCookiePayload struct {
	SessionNo    string `json:"s"`
	PrincipalID  string `json:"p"`
	ClientID     string `json:"c,omitempty"`
	Role         string `json:"r,omitempty"`
	RefreshToken string `json:"t"`
}

func (h *Handler) Refresh(c *echo.Context) error {
	var req refreshReq
	if c.Request().ContentLength != 0 {
		if err := c.Bind(&req); err != nil && !errors.Is(err, io.EOF) {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
		}
	}
	if strings.TrimSpace(req.RefreshToken) == "" || strings.TrimSpace(req.SessionNo) == "" || strings.TrimSpace(req.PrincipalID) == "" {
		if cp, ok := readHostOnlyRefreshCookie(c); ok {
			if strings.TrimSpace(req.SessionNo) == "" {
				req.SessionNo = cp.SessionNo
			}
			if strings.TrimSpace(req.PrincipalID) == "" {
				req.PrincipalID = cp.PrincipalID
			}
			if strings.TrimSpace(req.ClientID) == "" {
				req.ClientID = cp.ClientID
			}
			if strings.TrimSpace(req.Role) == "" {
				req.Role = cp.Role
			}
			if strings.TrimSpace(req.RefreshToken) == "" {
				req.RefreshToken = cp.RefreshToken
			}
		}
	}
	if strings.TrimSpace(req.SessionNo) == "" && strings.TrimSpace(req.PrincipalID) == "" && strings.TrimSpace(req.RefreshToken) == "" {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	uid, err := uuid.Parse(req.PrincipalID)
	if err != nil || strings.TrimSpace(req.SessionNo) == "" || strings.TrimSpace(req.RefreshToken) == "" {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}

	out, err := h.refresh.Handle(c.Request().Context(), authncmd.RefreshInput{
		SessionNo:    req.SessionNo,
		PrincipalID:  uid,
		ClientID:     req.ClientID,
		Role:         req.Role,
		RefreshToken: req.RefreshToken,
		MaskedIP:     maskIP(c.RealIP()),
		UserAgent:    c.Request().UserAgent(),
	})
	if err != nil {
		if errors.Is(err, authndomain.ErrInvalidToken) || errors.Is(err, authndomain.ErrRefreshReplay) {
			clearHostOnlyAuthCookies(c, c.Request().TLS != nil)
			return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}

	setHostOnlyAuthCookies(c, out, req.ClientID, c.Request().TLS != nil)
	return response.Success(c, out)
}

func (h *Handler) Logout(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if err := h.logout.Handle(c.Request().Context(), authncmd.LogoutInput{
		SessionNo:   principal.SessionNo,
		PrincipalID: principal.ID,
		ClientID:    principal.ClientID,
	}); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	clearHostOnlyAuthCookies(c, c.Request().TLS != nil)
	return response.Success(c, map[string]bool{"ok": true})
}

// setHostOnlyAuthCookies 强制 Host-Only Cookie（不设 Domain），访问凭据供常规接口验票，
// 续签凭据仅限 Path=/v1/iam/authn/me 且 HttpOnly，防子域共享与脚本窃取（规范 §9.1）。
func setHostOnlyAuthCookies(c *echo.Context, out authncmd.LoginOutput, clientID string, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    out.AccessToken,
		Path:     "/",
		MaxAge:   accessCookieMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	if strings.TrimSpace(out.RefreshToken) != "" && strings.TrimSpace(out.SessionNo) != "" {
		raw, err := json.Marshal(refreshCookiePayload{
			SessionNo:    out.SessionNo,
			PrincipalID:  out.PrincipalID.String(),
			ClientID:     strings.TrimSpace(clientID),
			Role:         strings.TrimSpace(out.Role),
			RefreshToken: out.RefreshToken,
		})
		if err == nil {
			c.SetCookie(&http.Cookie{
				Name:     refreshCookieName,
				Value:    base64.RawURLEncoding.EncodeToString(raw),
				Path:     refreshCookiePath,
				MaxAge:   refreshCookieMaxAge,
				HttpOnly: true,
				Secure:   secure,
				SameSite: http.SameSiteLaxMode,
			})
		}
	}
}

func readHostOnlyRefreshCookie(c *echo.Context) (refreshCookiePayload, bool) {
	cookie, err := c.Cookie(refreshCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return refreshCookiePayload{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cookie.Value))
	if err != nil {
		return refreshCookiePayload{}, false
	}
	var payload refreshCookiePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return refreshCookiePayload{}, false
	}
	if strings.TrimSpace(payload.SessionNo) == "" || strings.TrimSpace(payload.PrincipalID) == "" || strings.TrimSpace(payload.RefreshToken) == "" {
		return refreshCookiePayload{}, false
	}
	return payload, true
}

func clearHostOnlyAuthCookies(c *echo.Context, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	c.SetCookie(&http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// maskIP 对审计日志中的客户端 IP 脱敏，避免落库完整原始 IP（规范 §9.7）。
func maskIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if idx := strings.LastIndex(ip, "."); idx > 0 {
		return ip[:idx] + ".0"
	}
	if idx := strings.Index(ip, ":"); idx > 0 {
		return ip[:idx] + "::"
	}
	return ""
}
