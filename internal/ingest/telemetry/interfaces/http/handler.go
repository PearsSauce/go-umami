package http

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	"umami-go/shared/common/apperr"
	"umami-go/shared/common/clientinfo"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册泳道 3 公开错误采集端点 POST /api/error（64 KiB 硬限、内存/Redis 令牌桶防风暴、无同步库写事务）。
type Handler struct {
	sites   teledomain.WebsiteLookup
	limiter teledomain.ErrorRateLimiter
	spool   *teleworker.Spool
	salt    string
}

func NewHandler(
	sites teledomain.WebsiteLookup,
	limiter teledomain.ErrorRateLimiter,
	spool *teleworker.Spool,
) *Handler {
	return &Handler{
		sites:   sites,
		limiter: limiter,
		spool:   spool,
	}
}

// WithSalt 绑定与事件采集一致的月度会话派生盐值，使匿名浏览器报错可归并到同一 affected_sessions。
func (h *Handler) WithSalt(salt string) *Handler {
	h.salt = strings.TrimSpace(salt)
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: lane3-error
	e.POST("/api/error", h.ReportError)
}

type reportErrorReq struct {
	Website     string          `json:"website"`
	SessionID   string          `json:"session_id"`
	URL         string          `json:"url"`
	Name        string          `json:"name"`
	Message     string          `json:"message"`
	Stack       string          `json:"stack"`
	Release     string          `json:"release"`
	Environment string          `json:"environment"`
	Browser     string          `json:"browser"`
	OS          string          `json:"os"`
	Device      string          `json:"device"`
	OccurredAt  int64           `json:"occurred_at"`
	Metadata    json.RawMessage `json:"metadata"`
}

func (h *Handler) ReportError(c *echo.Context) error {
	rawBody, err := io.ReadAll(io.LimitReader(c.Request().Body, teledomain.MaxErrorPayloadBytes+1))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if len(rawBody) > teledomain.MaxErrorPayloadBytes {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidBody, "错误上报载荷超过 64 KiB 上限", teledomain.ErrPayloadTooLarge))
	}

	var req reportErrorReq
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	siteID, err := uuid.Parse(strings.TrimSpace(req.Website))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}

	now := time.Now().UTC()
	// 先过站点级内存令牌桶，错误风暴在触碰数据库前即被拦下（规范 §9.2）。
	if !h.limiter.Allow(siteID, now) {
		return response.FailErr(c, apperr.New(apperr.CodeRateLimited, teledomain.ErrRateLimited))
	}

	active, err := h.sites.ExistsActive(c.Request().Context(), siteID)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	if !active {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, teledomain.ErrUnknownWebsite))
	}

	ua := strings.TrimSpace(c.Request().UserAgent())
	clientIP := strings.TrimSpace(c.RealIP())

	sessID, err := uuid.Parse(strings.TrimSpace(req.SessionID))
	if err != nil {
		if clientIP != "" || ua != "" {
			sessID = clientinfo.DeriveSessionID(siteID, clientIP, ua, clientinfo.MonthSaltPeriod(now), h.salt)
		} else {
			sessID = idgen.MustNewV7()
		}
	}
	browser := strings.TrimSpace(req.Browser)
	osName := strings.TrimSpace(req.OS)
	device := strings.TrimSpace(req.Device)
	if ua != "" && (browser == "" || osName == "" || device == "") {
		uaBrowser, uaOS, uaDevice := clientinfo.ParseUserAgent(ua)
		if browser == "" {
			browser = uaBrowser
		}
		if osName == "" {
			osName = uaOS
		}
		if device == "" {
			device = uaDevice
		}
	}
	var occurredAt time.Time
	if req.OccurredAt > 0 {
		occurredAt = time.UnixMilli(req.OccurredAt).UTC()
	}

	rec, err := teledomain.BuildErrorRecord(teledomain.ErrorInput{
		WebsiteID:   siteID,
		SessionID:   sessID,
		URLPath:     req.URL,
		Name:        req.Name,
		Message:     req.Message,
		Stack:       req.Stack,
		Release:     req.Release,
		Environment: req.Environment,
		Browser:     browser,
		OS:          osName,
		Device:      device,
		Metadata:    req.Metadata,
		OccurredAt:  occurredAt,
	}, now)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}

	if !h.spool.Enqueue(rec) {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
	}
	return response.Success(c, map[string]any{
		"accepted":    true,
		"fingerprint": rec.Fingerprint,
	})
}
