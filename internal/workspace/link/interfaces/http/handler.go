package http

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	linkcmd "umami-go/internal/workspace/link/application/command"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册短链与像素客户面管理端点（/v1/workspace/link/me/...）及公开协议端点（/q/:slug、/p/:slug）。
type Handler struct {
	manage *linkcmd.ManageLinks
	list   *linkquery.ListLinks
	authMW echo.MiddlewareFunc
}

func NewHandler(
	manage *linkcmd.ManageLinks,
	list *linkquery.ListLinks,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{manage: manage, list: list, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: short-link
	e.GET("/q/:slug", h.RedirectShortLink)
	// public-protocol: tracking-pixel
	e.GET("/p/:slug", h.ServeTrackingPixel)

	// perm: me.workspace.link.read
	e.GET("/v1/workspace/link/me/:website_id", h.ListLinks, h.authMW)
	// perm: me.workspace.link.write
	e.POST("/v1/workspace/link/me/:website_id", h.CreateLink, h.authMW)
	// perm: me.workspace.link.write
	e.PATCH("/v1/workspace/link/me/:website_id/:link_id", h.UpdateLink, h.authMW)
	// perm: me.workspace.link.write
	e.DELETE("/v1/workspace/link/me/:website_id/:link_id", h.DeleteLink, h.authMW)
	// perm: me.workspace.link.read
	e.GET("/v1/workspace/link/me/:website_id/:link_id/hits", h.ListLinkHits, h.authMW)
}

func (h *Handler) RedirectShortLink(c *echo.Context) error {
	item, err := h.manage.HandleHitAndResolve(
		c.Request().Context(),
		c.Param("slug"),
		linkdomain.KindLink,
		c.Request().Referer(),
		c.Request().UserAgent(),
	)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	target, err := linkdomain.ValidateTargetURL(linkdomain.KindLink, item.TargetURL)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, err))
	}
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Robots-Tag", "noindex, nofollow")
	return c.Redirect(http.StatusFound, target)
}

func (h *Handler) ServeTrackingPixel(c *echo.Context) error {
	if _, err := h.manage.HandleHitAndResolve(
		c.Request().Context(),
		c.Param("slug"),
		linkdomain.KindPixel,
		c.Request().Referer(),
		c.Request().UserAgent(),
	); err != nil {
		return response.FailErr(c, mapError(err))
	}
	hdr := c.Response().Header()
	hdr.Set("Content-Type", "image/gif")
	hdr.Set("Content-Length", strconv.Itoa(len(linkdomain.TransparentGIF1x1)))
	hdr.Set("Cache-Control", "no-store, no-cache, must-revalidate")
	hdr.Set("Pragma", "no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	return c.Blob(http.StatusOK, "image/gif", linkdomain.TransparentGIF1x1)
}

func (h *Handler) ListLinks(c *echo.Context) error {
	principal, siteID, err := parseLinkAuth(c, "websites:read")
	if err != nil {
		return response.FailErr(c, err)
	}
	items, err := h.list.HandleListLinks(c.Request().Context(), principal.ID, siteID, c.QueryParam("kind"))
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

type createLinkReq struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	TargetURL string `json:"target_url"`
}

func (h *Handler) CreateLink(c *echo.Context) error {
	principal, siteID, err := parseLinkAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	var req createLinkReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	item, err := h.manage.HandleCreateLink(c.Request().Context(), linkcmd.CreateLinkInput{
		ActorID:   principal.ID,
		WebsiteID: siteID,
		Kind:      req.Kind,
		Name:      req.Name,
		Slug:      req.Slug,
		TargetURL: req.TargetURL,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, item)
}

type updateLinkReq struct {
	Name      *string `json:"name"`
	TargetURL *string `json:"target_url"`
	Enabled   *bool   `json:"enabled"`
}

func (h *Handler) UpdateLink(c *echo.Context) error {
	principal, siteID, err := parseLinkAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	linkID, err := uuid.Parse(c.Param("link_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateLinkReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	item, err := h.manage.HandleUpdateLink(c.Request().Context(), linkcmd.UpdateLinkInput{
		ActorID:   principal.ID,
		WebsiteID: siteID,
		LinkID:    linkID,
		Name:      req.Name,
		TargetURL: req.TargetURL,
		Enabled:   req.Enabled,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, item)
}

func (h *Handler) DeleteLink(c *echo.Context) error {
	principal, siteID, err := parseLinkAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	linkID, err := uuid.Parse(c.Param("link_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manage.HandleDeleteLink(c.Request().Context(), principal.ID, siteID, linkID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"ok": true})
}

func (h *Handler) ListLinkHits(c *echo.Context) error {
	principal, siteID, err := parseLinkAuth(c, "websites:read")
	if err != nil {
		return response.FailErr(c, err)
	}
	linkID, err := uuid.Parse(c.Param("link_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	limit := int32(30)
	if raw := strings.TrimSpace(c.QueryParam("limit")); raw != "" {
		if n, convErr := strconv.ParseInt(raw, 10, 32); convErr == nil {
			limit = int32(n)
		}
	}
	items, err := h.list.HandleListLinkHits(c.Request().Context(), principal.ID, siteID, linkID, limit)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func parseLinkAuth(c *echo.Context, scope string) (auth.Principal, uuid.UUID, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.HasScope(scope) {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeForbidden, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, linkdomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, linkdomain.ErrWebsiteNotFound), errors.Is(err, linkdomain.ErrLinkNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, linkdomain.ErrSlugConflict):
		return apperr.WithMessage(apperr.CodeConflict, "该短码已被占用，请更换后重试", err)
	case errors.Is(err, linkdomain.ErrInvalidKind),
		errors.Is(err, linkdomain.ErrInvalidName),
		errors.Is(err, linkdomain.ErrInvalidSlug),
		errors.Is(err, linkdomain.ErrInvalidTargetURL):
		return apperr.New(apperr.CodeInvalidRequest, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
