package http

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	apikeycmd "umami-go/internal/iam/apikey/application/command"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeydomain "umami-go/internal/iam/apikey/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/iam/apikey/me 开放 API Key 管理端点（四层同形，规范 §2.5）。
type Handler struct {
	create *apikeycmd.CreateAPIKey
	revoke *apikeycmd.RevokeAPIKey
	list   *apikeyquery.ListAPIKeys
	authMW echo.MiddlewareFunc
}

func NewHandler(
	create *apikeycmd.CreateAPIKey,
	revoke *apikeycmd.RevokeAPIKey,
	list *apikeyquery.ListAPIKeys,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{create: create, revoke: revoke, list: list, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.iam.apikey.read
	e.GET("/v1/iam/apikey/me", h.List, h.authMW)
	// perm: me.iam.apikey.write
	e.POST("/v1/iam/apikey/me", h.Create, h.authMW)
	// perm: me.iam.apikey.write
	e.DELETE("/v1/iam/apikey/me/:id", h.Revoke, h.authMW)
}

type createKeyReq struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	WebsiteIDs    []string `json:"website_ids,omitempty"`
	ExpiresInDays int      `json:"expires_in_days"`
}

func (h *Handler) List(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, apikeydomain.ErrAPIKeyForbidden))
	}
	items, err := h.list.Handle(c.Request().Context(), principal.ID)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) Create(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	// 禁止使用已泄露的 API Key 反向签发新 API Key，强制交互式登录会话执行密钥管理。
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, apikeydomain.ErrAPIKeyForbidden))
	}
	var req createKeyReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().UTC().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}
	websiteIDs := make([]uuid.UUID, 0, len(req.WebsiteIDs))
	for _, rawID := range req.WebsiteIDs {
		id, pErr := uuid.Parse(rawID)
		if pErr != nil || id == uuid.Nil {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, apikeydomain.ErrInvalidWebsiteIDs))
		}
		websiteIDs = append(websiteIDs, id)
	}
	issued, err := h.create.Handle(c.Request().Context(), apikeycmd.CreateAPIKeyInput{
		UserID:     principal.ID,
		Name:       req.Name,
		Scopes:     req.Scopes,
		WebsiteIDs: websiteIDs,
		ExpiresAt:  expiresAt,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, issued)
}

func (h *Handler) Revoke(c *echo.Context) error {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
	}
	if principal.AuthKind == "apikey" {
		return response.FailErr(c, apperr.New(apperr.CodeForbidden, apikeydomain.ErrAPIKeyForbidden))
	}
	keyID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.revoke.Handle(c.Request().Context(), principal.ID, keyID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]bool{"ok": true})
}

func mapError(err error) error {
	switch {
	case errors.Is(err, apikeydomain.ErrInvalidKeyName),
		errors.Is(err, apikeydomain.ErrInvalidScopes),
		errors.Is(err, apikeydomain.ErrInvalidWebsiteIDs),
		errors.Is(err, apikeydomain.ErrInvalidExpiry):
		return apperr.New(apperr.CodeInvalidRequest, err)
	case errors.Is(err, apikeydomain.ErrAPIKeyForbidden),
		errors.Is(err, apikeydomain.ErrAdminScopeForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, apikeydomain.ErrKeyNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
