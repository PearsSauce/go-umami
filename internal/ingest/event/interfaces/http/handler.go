package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	eventdomain "umami-go/internal/ingest/event/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/response"
)

const (
	sendBodyLimitBytes  = 64 << 10  // 64 KiB（规范 §7.6）
	batchBodyLimitBytes = 512 << 10 // 512 KiB（规范 §7.6）
	maxBatchItems       = 100
)

// Handler 注册泳道 1 公开采集端点（/api/send 与 /api/batch）。
// 热路径严禁同步开启数据库事务，经规范化校验后直接追加本地环形 WAL 立刻返回 200（规范 §4.3）。
type Handler struct {
	websites eventdomain.WebsiteLookup
	buffer   eventdomain.EventBuffer
	geo      eventdomain.GeoLocator
	salt     string
}

func NewHandler(websites eventdomain.WebsiteLookup, buffer eventdomain.EventBuffer, salt string) *Handler {
	return &Handler{
		websites: websites,
		buffer:   buffer,
		salt:     salt,
	}
}

// WithGeoLocator 挂载事务外无阻塞 IP 归属地解析器（缺省为空实现，用于离线单测与禁用场景）。
func (h *Handler) WithGeoLocator(geo eventdomain.GeoLocator) *Handler {
	h.geo = geo
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: ingest-send
	e.POST("/api/send", h.Send, middleware.BodyLimit(sendBodyLimitBytes))
	// public-protocol: ingest-batch
	e.POST("/api/batch", h.Batch, middleware.BodyLimit(batchBodyLimitBytes))
}

type sendEnvelope struct {
	Type    string      `json:"type"`
	Payload sendPayload `json:"payload"`
}

type sendPayload struct {
	Website   string          `json:"website"`
	URL       string          `json:"url"`
	Referrer  string          `json:"referrer"`
	Title     string          `json:"title"`
	Hostname  string          `json:"hostname"`
	Screen    string          `json:"screen"`
	Language  string          `json:"language"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
}

func (h *Handler) Send(c *echo.Context) error {
	var env sendEnvelope
	if err := c.Bind(&env); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	clientIP := extractClientIP(c)
	geo := h.resolveGeo(c, clientIP)

	ev, filtered, err := h.prepareOne(c, env.Payload, clientIP, geo, time.Now().UTC())
	if err != nil {
		return response.FailErr(c, err)
	}
	if filtered {
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	}
	if err := h.buffer.Append(ev); err != nil {
		if errors.Is(err, eventdomain.ErrWALFull) {
			return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}

	c.Response().Header().Set("x-umami-cache", ev.SessionID.String())
	return c.JSON(http.StatusOK, map[string]any{
		"ok":         true,
		"session_id": ev.SessionID.String(),
	})
}

func (h *Handler) Batch(c *echo.Context) error {
	var envelopes []sendEnvelope
	if err := c.Bind(&envelopes); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if len(envelopes) == 0 || len(envelopes) > maxBatchItems {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, nil))
	}

	now := time.Now().UTC()
	clientIP := extractClientIP(c)
	geo := h.resolveGeo(c, clientIP)
	accepted := make([]eventdomain.NormalizedEvent, 0, len(envelopes))
	filteredCount := 0
	for _, env := range envelopes {
		ev, filtered, err := h.prepareOne(c, env.Payload, clientIP, geo, now)
		if err != nil {
			filteredCount++
			continue
		}
		if filtered {
			filteredCount++
			continue
		}
		accepted = append(accepted, ev)
	}
	if len(accepted) > 0 {
		if err := h.buffer.Append(accepted...); err != nil {
			if errors.Is(err, eventdomain.ErrWALFull) {
				return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
			}
			return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
		}
	}

	return c.JSON(http.StatusOK, map[string]int{
		"accepted": len(accepted),
		"filtered": filteredCount,
	})
}

func (h *Handler) prepareOne(
	c *echo.Context,
	p sendPayload,
	clientIP string,
	geo eventdomain.GeoLocation,
	now time.Time,
) (eventdomain.NormalizedEvent, bool, error) {
	siteID, err := uuid.Parse(p.Website)
	if err != nil {
		return eventdomain.NormalizedEvent{}, false, apperr.New(apperr.CodeInvalidRequest, err)
	}
	exists, err := h.websites.ExistsActive(c.Request().Context(), siteID)
	if err != nil {
		return eventdomain.NormalizedEvent{}, false, apperr.New(apperr.CodeInternal, err)
	}
	if !exists {
		return eventdomain.NormalizedEvent{}, false, apperr.New(apperr.CodeNotFound, nil)
	}

	var ts time.Time
	if p.Timestamp > 0 {
		ts = time.UnixMilli(p.Timestamp).UTC()
	}
	ev, err := eventdomain.NormalizeEvent(eventdomain.RawCollectInput{
		WebsiteID: siteID,
		URL:       p.URL,
		Referrer:  p.Referrer,
		Title:     p.Title,
		Hostname:  p.Hostname,
		Screen:    p.Screen,
		Language:  p.Language,
		EventName: p.Name,
		Props:     p.Data,
		ClientIP:  clientIP,
		UserAgent: c.Request().UserAgent(),
		Country:   geo.Country,
		Region:    geo.Region,
		City:      geo.City,
		Latitude:  geo.Latitude,
		Longitude: geo.Longitude,
		Timestamp: ts,
		Now:       now,
		Salt:      h.salt,
	})
	if err != nil {
		if errors.Is(err, eventdomain.ErrBotFiltered) {
			return eventdomain.NormalizedEvent{}, true, nil
		}
		return eventdomain.NormalizedEvent{}, false, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return ev, false, nil
}

func (h *Handler) resolveGeo(c *echo.Context, clientIP string) eventdomain.GeoLocation {
	var geo eventdomain.GeoLocation
	if h.geo != nil {
		geo = h.geo.Lookup(c.Request().Context(), clientIP)
	}
	if geo.Country != "" {
		return geo
	}
	// 当客户端为内网地址或上游服务不可用时，回退读取反向代理/CDN 注入的地理请求头。
	hdr := c.Request().Header
	country := firstHeader(hdr, "CF-IPCountry", "X-Vercel-IP-Country", "X-Geo-Country")
	if len(country) == 2 && !strings.EqualFold(country, "XX") && !strings.EqualFold(country, "T1") {
		geo.Country = strings.ToUpper(country)
		geo.Region = firstHeader(hdr, "X-Vercel-IP-Country-Region", "CF-Region", "X-Geo-Region")
		geo.City = firstHeader(hdr, "X-Vercel-IP-City", "CF-IPCity", "X-Geo-City")
	}
	return geo
}

func extractClientIP(c *echo.Context) string {
	if xff := strings.TrimSpace(c.Request().Header.Get("X-Forwarded-For")); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			cand := strings.TrimSpace(part)
			if addr, err := netip.ParseAddr(cand); err == nil {
				return addr.Unmap().String()
			}
		}
	}
	if xri := strings.TrimSpace(c.Request().Header.Get("X-Real-IP")); xri != "" {
		if addr, err := netip.ParseAddr(xri); err == nil {
			return addr.Unmap().String()
		}
	}
	return strings.TrimSpace(c.RealIP())
}

func firstHeader(h http.Header, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(h.Get(k)); v != "" {
			return v
		}
	}
	return ""
}
