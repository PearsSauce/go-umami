package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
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
	limiter  eventdomain.SiteRateLimiter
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

// WithRateLimiter 挂载单站点内存令牌桶限流器，防止单一站点突发流量耗尽全局 WAL。
func (h *Handler) WithRateLimiter(limiter eventdomain.SiteRateLimiter) *Handler {
	h.limiter = limiter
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
	Tag       string          `json:"tag"`
	ID        string          `json:"id"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
}

func (h *Handler) Send(c *echo.Context) error {
	var env sendEnvelope
	if err := c.Bind(&env); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	now := time.Now().UTC()
	clientIP := extractClientIP(c)

	// 先完成参数规范化、站点存在性校验、Bot 过滤与令牌桶限流，放行后再解析 IP 归属地，
	// 防止无效站点探测、爬虫洪峰或超限流量消耗上游 GeoIP 并发配额。
	ev, filtered, err := h.prepareOne(c, env.Type, env.Payload, clientIP, now)
	if err != nil {
		return response.FailErr(c, err)
	}
	if filtered {
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	}
	if h.limiter != nil {
		if allowed, retrySec := h.limiter.Allow(ev.WebsiteID, 1, now); !allowed {
			c.Response().Header().Set("Retry-After", strconv.Itoa(retrySec))
			return response.FailErr(c, apperr.New(apperr.CodeRateLimited, nil))
		}
	}
	ev.ApplyGeo(h.resolveGeo(c, clientIP))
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
	candidates := make([]eventdomain.NormalizedEvent, 0, len(envelopes))
	filteredCount := 0
	for _, env := range envelopes {
		ev, filtered, err := h.prepareOne(c, env.Type, env.Payload, clientIP, now)
		if err != nil {
			filteredCount++
			continue
		}
		if filtered {
			filteredCount++
			continue
		}
		candidates = append(candidates, ev)
	}

	accepted := candidates
	rateLimitedCount := 0
	maxRetrySec := 0
	if h.limiter != nil && len(candidates) > 0 {
		perSite := make(map[uuid.UUID][]eventdomain.NormalizedEvent)
		siteOrder := make([]uuid.UUID, 0, 4)
		for _, ev := range candidates {
			if _, seen := perSite[ev.WebsiteID]; !seen {
				siteOrder = append(siteOrder, ev.WebsiteID)
			}
			perSite[ev.WebsiteID] = append(perSite[ev.WebsiteID], ev)
		}
		accepted = make([]eventdomain.NormalizedEvent, 0, len(candidates))
		for _, siteID := range siteOrder {
			group := perSite[siteID]
			if allowed, retrySec := h.limiter.Allow(siteID, len(group), now); allowed {
				accepted = append(accepted, group...)
			} else {
				rateLimitedCount += len(group)
				if retrySec > maxRetrySec {
					maxRetrySec = retrySec
				}
			}
		}
		if len(accepted) == 0 && rateLimitedCount > 0 {
			c.Response().Header().Set("Retry-After", strconv.Itoa(maxRetrySec))
			return response.FailErr(c, apperr.New(apperr.CodeRateLimited, nil))
		}
	}

	if len(accepted) > 0 {
		geo := h.resolveGeo(c, clientIP)
		for i := range accepted {
			accepted[i].ApplyGeo(geo)
		}
		if err := h.buffer.Append(accepted...); err != nil {
			if errors.Is(err, eventdomain.ErrWALFull) {
				return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
			}
			return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
		}
	}

	return c.JSON(http.StatusOK, map[string]int{
		"accepted":     len(accepted),
		"filtered":     filteredCount,
		"rate_limited": rateLimitedCount,
	})
}

func (h *Handler) prepareOne(
	c *echo.Context,
	envType string,
	p sendPayload,
	clientIP string,
	now time.Time,
) (eventdomain.NormalizedEvent, bool, error) {
	siteID, err := uuid.Parse(p.Website)
	if err != nil {
		return eventdomain.NormalizedEvent{}, false, apperr.New(apperr.CodeInvalidRequest, err)
	}
	// 先过滤已知 Bot UA 再查站点，减少无意义站点存在性查询。
	if eventdomain.IsBotUserAgent(c.Request().UserAgent()) {
		return eventdomain.NormalizedEvent{}, true, nil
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
		WebsiteID:  siteID,
		Type:       envType,
		URL:        p.URL,
		Referrer:   p.Referrer,
		Title:      p.Title,
		Hostname:   p.Hostname,
		Screen:     p.Screen,
		Language:   p.Language,
		EventName:  p.Name,
		Tag:        p.Tag,
		IdentityID: p.ID,
		Props:      p.Data,
		ClientIP:   clientIP,
		UserAgent:  c.Request().UserAgent(),
		Timestamp:  ts,
		Now:        now,
		Salt:       h.salt,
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
	// 生产主链路已通过 cmd/fx/http.go 挂载受信任代理 IPExtractor（支持 True-Client-IP、反伪造 XFF 与 X-Real-IP），
	// 优先复用统一提取结果；仅在未挂载 IPExtractor 的独立单测 Echo 实例下回落本地头解析。
	if c.Echo() != nil && c.Echo().IPExtractor != nil {
		return strings.TrimSpace(c.RealIP())
	}
	if tcip := strings.TrimSpace(c.Request().Header.Get("True-Client-IP")); tcip != "" {
		if addr, err := netip.ParseAddr(tcip); err == nil {
			return addr.Unmap().String()
		}
	}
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
