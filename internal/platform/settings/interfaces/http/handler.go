package http

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/platform/settings/admin 管理面运行时配置端点与脱敏的公开站点元数据端点（四层同形，规范 §2.5 & §11）。
type Handler struct {
	store  *settingscmd.SettingsStore
	authMW echo.MiddlewareFunc
	env    config.EnvConfig
}

func NewHandler(store *settingscmd.SettingsStore, authMW echo.MiddlewareFunc, env config.EnvConfig) *Handler {
	return &Handler{store: store, authMW: authMW, env: env}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: public-site-settings
	e.GET("/v1/platform/settings/public", h.GetPublicSiteSettings)
	// perm: platform.settings.read
	e.GET("/v1/platform/settings/admin", h.GetSettings, h.authMW)
	// perm: platform.settings.write
	e.PATCH("/v1/platform/settings/admin", h.UpdateSettings, h.authMW)
	// perm: platform.settings.read
	e.GET("/v1/platform/settings/admin/retention/preview", h.PreviewRetention, h.authMW)
	// perm: platform.settings.write
	e.POST("/v1/platform/settings/admin/retention/run", h.RunRetention, h.authMW)
}

func (h *Handler) GetPublicSiteSettings(c *echo.Context) error {
	cur := h.store.Source()()
	return response.Success(c, cur.PublicView(h.env.IsDev()))
}

func (h *Handler) GetSettings(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	_ = principal
	fresh, err := h.store.Reload(c.Request().Context())
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	return response.Success(c, map[string]any{
		"settings":                 fresh,
		"app_env":                  h.env.AppEnv,
		"refresh_interval_seconds": int(settingsdomain.RefreshInterval.Seconds()),
	})
}

type updateSettingsReq struct {
	AllowPublicRegistration     bool     `json:"allow_public_registration"`
	DefaultDataRetentionDays    int      `json:"default_data_retention_days"`
	SummaryDataRetentionDays    *int     `json:"summary_data_retention_days"`
	HourlySummaryRetentionDays  *int     `json:"hourly_summary_retention_days"`
	MaxEventsPerMinutePerSite   int      `json:"max_events_per_minute_per_site"`
	AllowedWebhookDomains       []string `json:"allowed_webhook_domains"`
	RequireStepUpForAdminWrites bool     `json:"require_step_up_for_admin_writes"`
	SiteName                    *string  `json:"site_name"`
	SiteSubtitle                *string  `json:"site_subtitle"`
	SiteLogoURL                 *string  `json:"site_logo_url"`
	SiteFaviconURL              *string  `json:"site_favicon_url"`
	SiteURL                     *string  `json:"site_url"`
	FooterCopyright             *string  `json:"footer_copyright"`
	ICPBeian                    *string  `json:"icp_beian"`
	PublicSecurityBeian         *string  `json:"public_security_beian"`
	LoginNotice                 *string  `json:"login_notice"`
	DefaultTimezone             *string  `json:"default_timezone"`
	OIDCAutoProvision           *bool    `json:"oidc_auto_provision"`
	OIDCDefaultRole             *string  `json:"oidc_default_role"`
}

func (h *Handler) UpdateSettings(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	var req updateSettingsReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	// 对可选扩展品牌/OIDC 字段执行增量合并，保证仅传基础运维字段的旧客户端不会误清空站点名称与自动建号开关。
	cur := h.store.Source()()
	next := settingsdomain.RuntimeSettings{
		AllowPublicRegistration:     req.AllowPublicRegistration,
		DefaultDataRetentionDays:    req.DefaultDataRetentionDays,
		SummaryDataRetentionDays:    cur.SummaryDataRetentionDays,
		HourlySummaryRetentionDays:  cur.HourlySummaryRetentionDays,
		MaxEventsPerMinutePerSite:   req.MaxEventsPerMinutePerSite,
		AllowedWebhookDomains:       req.AllowedWebhookDomains,
		RequireStepUpForAdminWrites: req.RequireStepUpForAdminWrites,
		SiteName:                    cur.SiteName,
		SiteSubtitle:                cur.SiteSubtitle,
		SiteLogoURL:                 cur.SiteLogoURL,
		SiteFaviconURL:              cur.SiteFaviconURL,
		SiteURL:                     cur.SiteURL,
		FooterCopyright:             cur.FooterCopyright,
		ICPBeian:                    cur.ICPBeian,
		PublicSecurityBeian:         cur.PublicSecurityBeian,
		LoginNotice:                 cur.LoginNotice,
		DefaultTimezone:             cur.DefaultTimezone,
		OIDCAutoProvision:           cur.OIDCAutoProvision,
		OIDCDefaultRole:             cur.OIDCDefaultRole,
	}
	if req.SummaryDataRetentionDays != nil {
		next.SummaryDataRetentionDays = *req.SummaryDataRetentionDays
	}
	if req.HourlySummaryRetentionDays != nil {
		next.HourlySummaryRetentionDays = *req.HourlySummaryRetentionDays
	}
	if req.SiteName != nil {
		next.SiteName = *req.SiteName
	}
	if req.SiteSubtitle != nil {
		next.SiteSubtitle = *req.SiteSubtitle
	}
	if req.SiteLogoURL != nil {
		next.SiteLogoURL = *req.SiteLogoURL
	}
	if req.SiteFaviconURL != nil {
		next.SiteFaviconURL = *req.SiteFaviconURL
	}
	if req.SiteURL != nil {
		next.SiteURL = *req.SiteURL
	}
	if req.FooterCopyright != nil {
		next.FooterCopyright = *req.FooterCopyright
	}
	if req.ICPBeian != nil {
		next.ICPBeian = *req.ICPBeian
	}
	if req.PublicSecurityBeian != nil {
		next.PublicSecurityBeian = *req.PublicSecurityBeian
	}
	if req.LoginNotice != nil {
		next.LoginNotice = *req.LoginNotice
	}
	if req.DefaultTimezone != nil {
		next.DefaultTimezone = *req.DefaultTimezone
	}
	if req.OIDCAutoProvision != nil {
		next.OIDCAutoProvision = *req.OIDCAutoProvision
	}
	if req.OIDCDefaultRole != nil {
		next.OIDCDefaultRole = *req.OIDCDefaultRole
	}

	updated, err := h.store.HandleUpdateSettings(c.Request().Context(), settingscmd.UpdateSettingsInput{
		ActorID:       principal.ID,
		ActorRole:     principal.Role,
		ConfirmHeader: strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")),
		StepUpTicket:  strings.TrimSpace(c.Request().Header.Get("X-Umami-Step-Up")),
		Settings:      next,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{
		"settings":                 updated,
		"app_env":                  h.env.AppEnv,
		"refresh_interval_seconds": int(settingsdomain.RefreshInterval.Seconds()),
	})
}

func (h *Handler) PreviewRetention(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	detailOverride, err := parseOptionalIntParam(c.QueryParam("detail_days"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	summaryOverride, err := parseOptionalIntParam(c.QueryParam("summary_days"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	hourlyOverride, err := parseOptionalIntParam(c.QueryParam("hourly_days"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	preview, err := h.store.HandlePreviewRetention(
		c.Request().Context(),
		principal.Role,
		detailOverride,
		summaryOverride,
		hourlyOverride,
		time.Now().UTC(),
	)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, preview)
}

func (h *Handler) RunRetention(c *echo.Context) error {
	principal, err := requireAdminPrincipal(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	report, err := h.store.HandleRunRetentionPurge(c.Request().Context(), settingscmd.RunRetentionInput{
		ActorID:       principal.ID,
		ActorRole:     principal.Role,
		ConfirmHeader: strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")),
		StepUpTicket:  strings.TrimSpace(c.Request().Header.Get("X-Umami-Step-Up")),
		Now:           time.Now().UTC(),
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, report)
}

func parseOptionalIntParam(raw string) (*int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func requireAdminPrincipal(c *echo.Context) (auth.Principal, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if principal.AuthKind == "apikey" || principal.Role != "admin" {
		return auth.Principal{}, apperr.New(apperr.CodeForbidden, settingsdomain.ErrAdminRequired)
	}
	return principal, nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, settingsdomain.ErrAdminRequired):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, settingsdomain.ErrConfirmRequired):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "修改平台运行配置需携带请求头 X-Umami-Confirm: platform.settings.write", err)
	case errors.Is(err, settingsdomain.ErrStepUpRequired):
		return apperr.DemoteLoginGrade(apperr.WithMessage(apperr.CodeChallengeExpired, "当前变更需要有效的 X-Umami-Step-Up 二次确认票据", err))
	case errors.Is(err, settingsdomain.ErrInvalidSettingValue):
		return apperr.WithMessage(apperr.CodeInvalidRequest, "运行配置值超出允许范围或域名不符合安全白名单", err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
