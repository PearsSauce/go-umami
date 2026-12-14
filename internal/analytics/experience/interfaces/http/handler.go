package http

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	expcmd "umami-go/internal/analytics/experience/application/command"
	expquery "umami-go/internal/analytics/experience/application/query"
	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/analytics/experience/me 录屏回放、热图、错误监控与 Core Web Vitals 端点（四层同形，规范 §2.5、§9.2）。
type Handler struct {
	exp         *expquery.GetExperience
	updateIssue *expcmd.UpdateErrorIssue
	authMW      echo.MiddlewareFunc
}

func NewHandler(
	exp *expquery.GetExperience,
	updateIssue *expcmd.UpdateErrorIssue,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{
		exp:         exp,
		updateIssue: updateIssue,
		authMW:      authMW,
	}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/replays", h.ListReplays, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/replays/:session_id/chunks", h.ListReplayChunks, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/replays/:session_id/chunks/:chunk_id/stream", h.StreamReplayChunk, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/heatmaps", h.GetHeatmap, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/heatmaps/snapshot", h.StreamHeatmapSnapshot, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/errors", h.ListErrorIssues, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/errors/:issue_id/events", h.ListErrorEvents, h.authMW)
	// perm: me.analytics.experience.write
	e.PATCH("/v1/analytics/experience/me/:website_id/errors/:issue_id", h.UpdateErrorIssue, h.authMW)
	// perm: me.analytics.experience.read
	e.GET("/v1/analytics/experience/me/:website_id/vitals", h.GetVitals, h.authMW)
}

func (h *Handler) ListReplays(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	limit := parseLimit(c.QueryParam("limit"), 30)
	items, err := h.exp.HandleListReplays(c.Request().Context(), principal.ID, siteID, limit)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) ListReplayChunks(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	sessID, err := uuid.Parse(c.Param("session_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	items, err := h.exp.HandleListReplayChunks(c.Request().Context(), principal.ID, siteID, sessID)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

// StreamReplayChunk 鉴权通过后直接从按站 .pack 的精确区间零解压透传 gzip 帧给浏览器，不签发跨站预签名链接。
func (h *Handler) StreamReplayChunk(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	sessID, err := uuid.Parse(c.Param("session_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	chunkID, err := uuid.Parse(c.Param("chunk_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	rc, chunk, err := h.exp.HandleOpenReplayChunkStream(c.Request().Context(), principal.ID, siteID, sessID, chunkID)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	defer func() { _ = rc.Close() }()

	hdr := c.Response().Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	if chunk.Encoding == "gzip" {
		hdr.Set("Content-Encoding", "gzip")
	}
	hdr.Set("Content-Length", strconv.FormatInt(chunk.ByteLength, 10))
	hdr.Set("Content-Security-Policy", "script-src 'self'; object-src 'none'")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "private, max-age=300")
	c.Response().WriteHeader(http.StatusOK)
	_, copyErr := io.Copy(c.Response(), rc)
	return copyErr
}

func (h *Handler) GetHeatmap(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	start, end := parseTimeWindow(c)
	res, err := h.exp.HandleGetHeatmap(c.Request().Context(), principal.ID, siteID, c.QueryParam("url_path"), start, end)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, res)
}

func (h *Handler) StreamHeatmapSnapshot(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	rc, snap, err := h.exp.HandleOpenHeatmapSnapshot(c.Request().Context(), principal.ID, siteID, c.QueryParam("url_path"))
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	defer func() { _ = rc.Close() }()

	hdr := c.Response().Header()
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Content-Encoding", "gzip")
	hdr.Set("Content-Length", strconv.FormatInt(snap.ByteLength, 10))
	hdr.Set("Content-Security-Policy", "default-src 'none'; script-src 'none'; object-src 'none'")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "private, max-age=120")
	c.Response().WriteHeader(http.StatusOK)
	_, copyErr := io.Copy(c.Response(), rc)
	return copyErr
}

func (h *Handler) ListErrorIssues(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	start, end := parseTimeWindow(c)
	limit := parseLimit(c.QueryParam("limit"), 50)
	items, err := h.exp.HandleListErrorIssues(c.Request().Context(), principal.ID, siteID, c.QueryParam("status"), start, end, limit)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

func (h *Handler) ListErrorEvents(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	issueID, err := uuid.Parse(c.Param("issue_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	limit := parseLimit(c.QueryParam("limit"), 30)
	items, err := h.exp.HandleListErrorEvents(c.Request().Context(), principal.ID, siteID, issueID, limit)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"items": items})
}

type updateErrorIssueReq struct {
	Status string `json:"status"`
}

func (h *Handler) UpdateErrorIssue(c *echo.Context) error {
	principal, siteID, err := parseExperienceWriteAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	issueID, err := uuid.Parse(c.Param("issue_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateErrorIssueReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	item, err := h.updateIssue.HandleUpdateIssueStatus(c.Request().Context(), principal.ID, siteID, issueID, req.Status)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, item)
}

func (h *Handler) GetVitals(c *echo.Context) error {
	principal, siteID, err := parseExperienceReadAuth(c)
	if err != nil {
		return response.FailErr(c, err)
	}
	start, end := parseTimeWindow(c)
	report, err := h.exp.HandleGetVitals(c.Request().Context(), principal.ID, siteID, c.QueryParam("url_path"), start, end)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, report)
}

func parseExperienceReadAuth(c *echo.Context) (auth.Principal, uuid.UUID, error) {
	return parseExperienceAuthWithScope(c, "analytics:read")
}

func parseExperienceWriteAuth(c *echo.Context) (auth.Principal, uuid.UUID, error) {
	return parseExperienceAuthWithScope(c, "websites:write")
}

func parseExperienceAuthWithScope(c *echo.Context, scope string) (auth.Principal, uuid.UUID, error) {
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

func parseTimeWindow(c *echo.Context) (time.Time, time.Time) {
	now := time.Now().UTC()
	start := now.Add(-30 * 24 * time.Hour)
	end := now.Add(time.Hour)
	if raw := strings.TrimSpace(c.QueryParam("start_at")); raw != "" {
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			start = ts.UTC()
		}
	}
	if raw := strings.TrimSpace(c.QueryParam("end_at")); raw != "" {
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			end = ts.UTC()
		}
	}
	return start, end
}

func parseLimit(raw string, fallback int32) int32 {
	if s := strings.TrimSpace(raw); s != "" {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil {
			return int32(n)
		}
	}
	return fallback
}

func mapError(err error) error {
	switch {
	case errors.Is(err, expdomain.ErrWebsiteForbidden), errors.Is(err, expdomain.ErrInvalidObjectKey):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, expdomain.ErrWebsiteNotFound),
		errors.Is(err, expdomain.ErrChunkNotFound),
		errors.Is(err, expdomain.ErrSnapshotNotFound),
		errors.Is(err, expdomain.ErrIssueNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, expdomain.ErrInvalidIssueStatus):
		return apperr.New(apperr.CodeInvalidRequest, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
