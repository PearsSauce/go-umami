package http

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	oidcBindCookieName  = "umami_oidc_bind"
	oidcBindCookiePath  = "/v1/iam/authn/me/oidc"
	oidcBindMaxAge      = 10 * 60
	accessCookieMaxAge  = 15 * 60
	refreshCookieMaxAge = 7 * 24 * 3600
)

// Handler 注册 /v1/iam/authn/me 认证端点。
type Handler struct {
	login    *authncmd.Login
	register *authncmd.Register
	refresh  *authncmd.Refresh
	logout   *authncmd.Logout
	oidc     *authncmd.OIDCAuth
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

// WithOIDC 挂载外部 OIDC（TqqSSO）认证、账号绑定与 Back-Channel Logout 用例。
func (h *Handler) WithOIDC(oidcUC *authncmd.OIDCAuth) *Handler {
	h.oidc = oidcUC
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: auth-providers
	e.GET("/v1/iam/authn/me/providers", h.GetProviders)
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/login", h.Login)
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/register", h.Register)
	// auth-surface: public-credential
	e.POST("/v1/iam/authn/me/refresh", h.Refresh)
	// auth-surface: oidc-start
	e.GET("/v1/iam/authn/me/oidc/start", h.StartOIDCLogin)
	// auth-surface: oidc-callback
	e.GET("/v1/iam/authn/me/oidc/callback", h.OIDCCallback)
	// auth-surface: oidc-backchannel-logout
	e.POST("/v1/iam/authn/me/oidc/backchannel-logout", h.OIDCBackchannelLogout)
	// perm: me.iam.authn.write
	e.POST("/v1/iam/authn/me/oidc/link/start", h.StartOIDCLink, h.authMW)
	// perm: me.iam.authn.logout
	e.POST("/v1/iam/authn/me/logout", h.Logout, h.authMW)
}

func (h *Handler) GetProviders(c *echo.Context) error {
	if h.oidc != nil {
		return response.Success(c, h.oidc.Providers())
	}
	return response.Success(c, authncmd.AuthProvidersView{
		LocalLoginEnabled:         true,
		PublicRegistrationEnabled: false,
		OIDC: authncmd.OIDCProviderInfo{
			Enabled:     false,
			Provider:    authndomain.OIDCProviderTqqSSO,
			DisplayName: "青桔通行证",
		},
	})
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	ClientID string `json:"client_id"`
}

func (h *Handler) Login(c *echo.Context) error {
	if h.oidc != nil && !h.oidc.LocalLoginEnabled() {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeForbidden, "当前实例已关闭本地口令登录，请使用统一身份认证登录", authndomain.ErrLocalLoginDisabled))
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

	setHostOnlyAuthCookies(c, out, req.ClientID, isSecureRequest(c))
	return response.Success(c, out)
}

func (h *Handler) Register(c *echo.Context) error {
	if h.oidc != nil && !h.oidc.LocalLoginEnabled() {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeForbidden, "当前实例已关闭本地账号注册，请使用统一身份认证登录", authndomain.ErrLocalLoginDisabled))
	}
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
	setHostOnlyAuthCookies(c, out, req.ClientID, isSecureRequest(c))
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
			clearHostOnlyAuthCookies(c, isSecureRequest(c))
			return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}

	setHostOnlyAuthCookies(c, out, req.ClientID, isSecureRequest(c))
	return response.Success(c, out)
}

func (h *Handler) StartOIDCLogin(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("Pragma", "no-cache")
	if h.oidc == nil || !h.oidc.Enabled() {
		return c.Redirect(http.StatusFound, "/login?sso_error=disabled")
	}
	returnTo := authncmd.SanitizeReturnTo(c.QueryParam("return_to"))
	existingBind := readOIDCBindingCookie(c)
	redirectURI := h.resolveOIDCRedirectURI(c)

	out, err := h.oidc.StartLogin(c.Request().Context(), redirectURI, returnTo, existingBind, time.Now().UTC())
	if err != nil {
		return c.Redirect(http.StatusFound, "/login?sso_error=provider_unavailable")
	}
	setOIDCBindingCookie(c, out.BindingToken, isSecureRequest(c))
	return c.Redirect(http.StatusFound, out.AuthorizeURL)
}

type startOIDCLinkReq struct {
	ReturnTo string `json:"return_to"`
}

func (h *Handler) StartOIDCLink(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, nil))
	}
	if h.oidc == nil || !h.oidc.Enabled() {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeServiceUnavailable, "当前实例未启用统一身份认证服务", authndomain.ErrOIDCDisabled))
	}
	var req startOIDCLinkReq
	if c.Request().ContentLength != 0 {
		if err := c.Bind(&req); err != nil && !errors.Is(err, io.EOF) {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
		}
	}
	returnTo := authncmd.SanitizeReturnTo(req.ReturnTo)
	if returnTo == "/" {
		returnTo = "/settings"
	}
	existingBind := readOIDCBindingCookie(c)
	redirectURI := h.resolveOIDCRedirectURI(c)

	out, err := h.oidc.StartLink(c.Request().Context(), principal.ID, redirectURI, returnTo, existingBind, time.Now().UTC())
	if err != nil {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeServiceUnavailable, "无法连接统一身份认证服务，请稍后重试", err))
	}
	setOIDCBindingCookie(c, out.BindingToken, isSecureRequest(c))
	return response.Success(c, map[string]string{"authorize_url": out.AuthorizeURL})
}

func (h *Handler) OIDCCallback(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("Pragma", "no-cache")
	secure := isSecureRequest(c)
	binding := readOIDCBindingCookie(c)
	clearOIDCBindingCookie(c, secure)

	if h.oidc == nil || !h.oidc.Enabled() {
		return c.Redirect(http.StatusFound, "/login?sso_error=disabled")
	}

	out, err := h.oidc.HandleCallback(c.Request().Context(), authncmd.OIDCCallbackInput{
		Code:         c.QueryParam("code"),
		State:        c.QueryParam("state"),
		UpstreamErr:  c.QueryParam("error"),
		BindingToken: binding,
		RedirectURI:  h.resolveOIDCRedirectURI(c),
		ClientID:     "console",
		MaskedIP:     maskIP(c.RealIP()),
		UserAgent:    c.Request().UserAgent(),
		Now:          time.Now().UTC(),
	})
	if err != nil {
		errCode := mapOIDCCallbackErrorCode(err, c.QueryParam("error"))
		target := "/login"
		if out.Intent == authndomain.OIDCIntentLink {
			target = authncmd.SanitizeReturnTo(out.ReturnTo)
			if target == "/" {
				target = "/settings"
			}
		}
		return c.Redirect(http.StatusFound, appendQueryParam(target, "sso_error", errCode))
	}

	if out.Intent == authndomain.OIDCIntentLink {
		target := authncmd.SanitizeReturnTo(out.ReturnTo)
		if target == "/" {
			target = "/settings"
		}
		return c.Redirect(http.StatusFound, appendQueryParam(target, "sso_linked", "1"))
	}

	setHostOnlyAuthCookies(c, out.Session, "console", secure)
	return c.Redirect(http.StatusFound, authncmd.SanitizeReturnTo(out.ReturnTo))
}

func (h *Handler) OIDCBackchannelLogout(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("Pragma", "no-cache")
	if h.oidc == nil || !h.oidc.Enabled() {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, authndomain.ErrOIDCDisabled))
	}
	rawToken := strings.TrimSpace(c.FormValue("logout_token"))
	if rawToken == "" {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "缺少 logout_token 参数", nil))
	}
	if _, err := h.oidc.HandleBackchannelLogout(
		c.Request().Context(),
		rawToken,
		maskIP(c.RealIP()),
		c.Request().UserAgent(),
		time.Now().UTC(),
	); err != nil {
		if errors.Is(err, authndomain.ErrInvalidToken) {
			return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidRequest, "注销令牌校验未通过", err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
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
	clearHostOnlyAuthCookies(c, isSecureRequest(c))
	return response.Success(c, map[string]bool{"ok": true})
}

func (h *Handler) resolveOIDCRedirectURI(c *echo.Context) string {
	if h.oidc != nil {
		if configured := strings.TrimSpace(h.oidc.ConfiguredRedirectURI()); configured != "" {
			return configured
		}
	}
	scheme := "http"
	if isSecureRequest(c) {
		scheme = "https"
	}
	return scheme + "://" + c.Request().Host + "/v1/iam/authn/me/oidc/callback"
}

func isSecureRequest(c *echo.Context) bool {
	if c.Request().TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(c.Request().Header.Get("X-Forwarded-Proto")), "https")
}

func setOIDCBindingCookie(c *echo.Context, token string, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     oidcBindCookieName,
		Value:    token,
		Path:     oidcBindCookiePath,
		MaxAge:   oidcBindMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func readOIDCBindingCookie(c *echo.Context) string {
	cookie, err := c.Cookie(oidcBindCookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}

func clearOIDCBindingCookie(c *echo.Context, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     oidcBindCookieName,
		Value:    "",
		Path:     oidcBindCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func mapOIDCCallbackErrorCode(err error, upstreamErr string) string {
	if strings.TrimSpace(upstreamErr) != "" {
		return "cancelled"
	}
	switch {
	case errors.Is(err, authndomain.ErrOIDCTransactionInvalid):
		return "invalid_state"
	case errors.Is(err, authndomain.ErrOIDCAutoProvisionOff):
		return "auto_provision_disabled"
	case errors.Is(err, authndomain.ErrOIDCIdentityConflict):
		return "identity_conflict"
	case errors.Is(err, authndomain.ErrOIDCUserDisabled):
		return "account_disabled"
	case errors.Is(err, authndomain.ErrOIDCDisabled):
		return "disabled"
	default:
		return "provider_error"
	}
}

func appendQueryParam(path, key, value string) string {
	u, err := url.Parse(path)
	if err != nil {
		return "/?" + url.Values{key: []string{value}}.Encode()
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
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
