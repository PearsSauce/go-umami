package http

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	"umami-go/shared/common/apperr"
	"umami-go/shared/common/clientinfo"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册泳道 1 扩展 Core Web Vitals 公开采集端点 POST /api/vitals（32 KiB 硬限、无同步库写事务）。
type Handler struct {
	sites vitalsdomain.WebsiteLookup
	spool *vitalsworker.Spool
	salt  string
}

func NewHandler(sites vitalsdomain.WebsiteLookup, spool *vitalsworker.Spool) *Handler {
	return &Handler{sites: sites, spool: spool}
}

// WithSalt 绑定与事件采集一致的月度会话派生盐值，使匿名浏览器性能样本与会话口径一致。
func (h *Handler) WithSalt(salt string) *Handler {
	h.salt = strings.TrimSpace(salt)
	return h
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: lane1-vitals
	e.POST("/api/vitals", h.ReportVitals)
}

type vitalItemReq struct {
	URL            string  `json:"url"`
	Metric         string  `json:"metric"`
	Value          float64 `json:"value"`
	NavigationType string  `json:"navigation_type"`
	Device         string  `json:"device"`
	Browser        string  `json:"browser"`
	Timestamp      int64   `json:"timestamp"`
}

type reportVitalsReq struct {
	Website        string         `json:"website"`
	SessionID      string         `json:"session_id"`
	URL            string         `json:"url"`
	Metric         string         `json:"metric"`
	Value          float64        `json:"value"`
	NavigationType string         `json:"navigation_type"`
	Device         string         `json:"device"`
	Browser        string         `json:"browser"`
	Timestamp      int64          `json:"timestamp"`
	Metrics        []vitalItemReq `json:"metrics"`
}

func (h *Handler) ReportVitals(c *echo.Context) error {
	rawBody, err := io.ReadAll(io.LimitReader(c.Request().Body, vitalsdomain.MaxVitalsPayloadBytes+1))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if len(rawBody) > vitalsdomain.MaxVitalsPayloadBytes {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidBody, "性能指标载荷超过 32 KiB 上限", vitalsdomain.ErrPayloadTooLarge))
	}

	var req reportVitalsReq
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	siteID, err := uuid.Parse(strings.TrimSpace(req.Website))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	active, err := h.sites.ExistsActive(c.Request().Context(), siteID)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	if !active {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, vitalsdomain.ErrUnknownWebsite))
	}

	now := time.Now().UTC()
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
	var uaBrowser, uaDevice string
	if ua != "" {
		uaBrowser, _, uaDevice = clientinfo.ParseUserAgent(ua)
	}

	items := req.Metrics
	if len(items) == 0 && strings.TrimSpace(req.Metric) != "" {
		items = []vitalItemReq{{
			URL:            req.URL,
			Metric:         req.Metric,
			Value:          req.Value,
			NavigationType: req.NavigationType,
			Device:         req.Device,
			Browser:        req.Browser,
			Timestamp:      req.Timestamp,
		}}
	}
	if len(items) == 0 || len(items) > vitalsdomain.MaxVitalsPerRequest {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, vitalsdomain.ErrInvalidPayload))
	}

	records := make([]vitalsdomain.VitalRecord, 0, len(items))
	for _, it := range items {
		urlPath := it.URL
		if strings.TrimSpace(urlPath) == "" {
			urlPath = req.URL
		}
		device := it.Device
		if strings.TrimSpace(device) == "" {
			device = req.Device
		}
		if strings.TrimSpace(device) == "" {
			device = uaDevice
		}
		browser := it.Browser
		if strings.TrimSpace(browser) == "" {
			browser = req.Browser
		}
		if strings.TrimSpace(browser) == "" {
			browser = uaBrowser
		}
		navType := it.NavigationType
		if strings.TrimSpace(navType) == "" {
			navType = req.NavigationType
		}
		var ts time.Time
		if it.Timestamp > 0 {
			ts = time.UnixMilli(it.Timestamp).UTC()
		}
		rec, buildErr := vitalsdomain.BuildVitalRecord(vitalsdomain.VitalInput{
			WebsiteID:      siteID,
			SessionID:      sessID,
			URLPath:        urlPath,
			MetricName:     it.Metric,
			MetricValue:    it.Value,
			NavigationType: navType,
			Device:         device,
			Browser:        browser,
			CreatedAt:      ts,
		}, now)
		if buildErr != nil {
			return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, buildErr))
		}
		records = append(records, rec)
	}

	accepted := 0
	for _, rec := range records {
		if !h.spool.Enqueue(rec) {
			return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, nil))
		}
		accepted++
	}
	return response.Success(c, map[string]any{
		"accepted": accepted,
	})
}
