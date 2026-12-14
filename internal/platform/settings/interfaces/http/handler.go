package http

import (
	"errors"
	"strings"

	"github.com/labstack/echo/v5"

	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/platform/settings/admin 管理面运行时配置端点（四层同形，规范 §2.5 & §11）。
type Handler struct {
	store  *settingscmd.SettingsStore
	authMW echo.MiddlewareFunc
}

func NewHandler(store *settingscmd.SettingsStore, authMW echo.MiddlewareFunc) *Handler {
	return &Handler{store: store, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: platform.settings.read
	e.GET("/v1/platform/settings/admin", h.GetSettings, h.authMW)
	// perm: platform.settings.write
	e.PATCH("/v1/platform/settings/admin", h.UpdateSettings, h.authMW)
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
		"refresh_interval_seconds": int(settingsdomain.RefreshInterval.Seconds()),
	})
}

type updateSettingsReq struct {
	AllowPublicRegistration     bool     `json:"allow_public_registration"`
	DefaultDataRetentionDays    int      `json:"default_data_retention_days"`
	MaxEventsPerMinutePerSite   int      `json:"max_events_per_minute_per_site"`
	ReplaySampleRate            float64  `json:"replay_sample_rate"`
	AllowedWebhookDomains       []string `json:"allowed_webhook_domains"`
	RequireStepUpForAdminWrites bool     `json:"require_step_up_for_admin_writes"`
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
	updated, err := h.store.HandleUpdateSettings(c.Request().Context(), settingscmd.UpdateSettingsInput{
		ActorID:       principal.ID,
		ActorRole:     principal.Role,
		ConfirmHeader: strings.TrimSpace(c.Request().Header.Get("X-Umami-Confirm")),
		StepUpTicket:  strings.TrimSpace(c.Request().Header.Get("X-Umami-Step-Up")),
		Settings: settingsdomain.RuntimeSettings{
			AllowPublicRegistration:     req.AllowPublicRegistration,
			DefaultDataRetentionDays:    req.DefaultDataRetentionDays,
			MaxEventsPerMinutePerSite:   req.MaxEventsPerMinutePerSite,
			ReplaySampleRate:            req.ReplaySampleRate,
			AllowedWebhookDomains:       req.AllowedWebhookDomains,
			RequireStepUpForAdminWrites: req.RequireStepUpForAdminWrites,
		},
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{
		"settings":                 updated,
		"refresh_interval_seconds": int(settingsdomain.RefreshInterval.Seconds()),
	})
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
