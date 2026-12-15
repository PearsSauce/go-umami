package domain

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	EventTypePageview int16 = 1
	EventTypeCustom   int16 = 2

	maxPastSkew    = 30 * 24 * time.Hour
	maxFutureSkew  = 5 * time.Minute
	maxPropsBytes  = 8 * 1024
	maxPathLen     = 500
	maxTitleLen    = 500
	maxHostnameLen = 100
	maxEventNameL  = 50
)

var (
	ErrInvalidWebsiteID     = errors.New("ingest: invalid website_id")
	ErrTimestampOutOfWindow = errors.New("ingest: event timestamp outside [now-30d, now+5m]")
	ErrBotFiltered          = errors.New("ingest: request filtered as bot")
	ErrInvalidProps         = errors.New("ingest: props must be valid json object within 8KiB")
	ErrWALFull              = errors.New("ingest: local ring wal reached capacity")
)

// umamiNamespaceUUID 用于派生无 Cookie 确定性会话与访次 UUIDv5，不落库任何原始 IP。
var umamiNamespaceUUID = uuid.MustParse("7a6d4954-2e91-4d39-9d51-29a6f6b40111")

// RawCollectInput 描述 /api/send 或 /api/batch 的单条原始上报入参。
// Props 按规范 §7.6 必须保持 json.RawMessage，严禁先解成 string。
type RawCollectInput struct {
	WebsiteID  uuid.UUID
	Type       string
	URL        string
	Referrer   string
	Title      string
	Hostname   string
	Screen     string
	Language   string
	EventName  string
	Tag        string
	IdentityID string
	Props      json.RawMessage
	ClientIP   string
	UserAgent  string
	Country    string
	Region     string
	City       string
	Latitude   *float64
	Longitude  *float64
	Timestamp  time.Time
	Now        time.Time
	Salt       string
}

// NormalizedEvent 是经边缘时间窗护栏、Bot 过滤、UA/URL 解析与无 Cookie 散列后的规范事件。
type NormalizedEvent struct {
	EventID        uuid.UUID       `json:"event_id"`
	WebsiteID      uuid.UUID       `json:"website_id"`
	SaltPeriod     time.Time       `json:"salt_period"`
	SessionID      uuid.UUID       `json:"session_id"`
	SessionSeq     int32           `json:"session_seq,omitempty"`
	VisitID        uuid.UUID       `json:"visit_id"`
	EventType      int16           `json:"event_type"`
	URLPath        string          `json:"url_path"`
	URLQuery       string          `json:"url_query"`
	ReferrerPath   string          `json:"referrer_path"`
	ReferrerQuery  string          `json:"referrer_query"`
	ReferrerDomain string          `json:"referrer_domain,omitempty"`
	PageTitle      string          `json:"page_title"`
	Hostname       string          `json:"hostname"`
	Browser        string          `json:"browser"`
	OS             string          `json:"os"`
	Device         string          `json:"device"`
	Screen         string          `json:"screen"`
	Language       string          `json:"language"`
	Country        string          `json:"country,omitempty"`
	Region         string          `json:"region,omitempty"`
	City           string          `json:"city,omitempty"`
	Latitude       *float64        `json:"latitude,omitempty"`
	Longitude      *float64        `json:"longitude,omitempty"`
	UTMSource      string          `json:"utm_source,omitempty"`
	UTMMedium      string          `json:"utm_medium,omitempty"`
	UTMCampaign    string          `json:"utm_campaign,omitempty"`
	EventName      string          `json:"event_name,omitempty"`
	Props          json.RawMessage `json:"props,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

// NormalizeEvent 在领域层执行全部无 I/O 纯判据校验与字段规范化（通则 §2.1）。
func NormalizeEvent(in RawCollectInput) (NormalizedEvent, error) {
	if in.WebsiteID == uuid.Nil {
		return NormalizedEvent{}, ErrInvalidWebsiteID
	}
	if IsBotUserAgent(in.UserAgent) {
		return NormalizedEvent{}, ErrBotFiltered
	}

	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	eventTime := in.Timestamp.UTC()
	if eventTime.IsZero() {
		eventTime = now
	}
	// 边缘时间窗护栏 [now-30d, now+5m]：阻断畸形历史时间写入 7d 后 Hypercore 压缩块引发解压风暴（规范 §9.2）。
	if eventTime.Before(now.Add(-maxPastSkew)) || eventTime.After(now.Add(maxFutureSkew)) {
		return NormalizedEvent{}, ErrTimestampOutOfWindow
	}

	cleanProps, err := validateAndEnrichProps(in.Props, in.Tag, in.IdentityID)
	if err != nil {
		return NormalizedEvent{}, err
	}

	urlPath, urlQuery, utmSource, utmMedium, utmCampaign := parseURLAndUTM(in.URL)
	refDomain, refPath, refQuery := parseReferrer(in.Referrer, in.Hostname)
	browser, osName, device := parseUserAgent(in.UserAgent)

	saltPeriod := MonthSaltPeriod(eventTime)
	sessionID := DeriveSessionID(in.WebsiteID, in.ClientIP, in.UserAgent, saltPeriod, in.Salt)
	visitID := DeriveVisitID(sessionID, eventTime)

	eventType := EventTypePageview
	eventName := truncate(strings.TrimSpace(in.EventName), maxEventNameL)
	// umami.identify 上报映射到受控自定义事件 $identify，保证与事件表 CHECK(event_type IN (1, 2)) 兼容且可在事件属性聚合中检索。
	if strings.EqualFold(strings.TrimSpace(in.Type), "identify") && eventName == "" {
		eventName = "$identify"
	}
	if eventName != "" {
		eventType = EventTypeCustom
	}

	country := strings.ToUpper(strings.TrimSpace(in.Country))
	if len(country) != 2 {
		country = ""
	}
	region := truncate(strings.TrimSpace(in.Region), 100)
	city := truncate(strings.TrimSpace(in.City), 100)
	var lat, lng *float64
	if in.Latitude != nil && in.Longitude != nil {
		lv, gv := *in.Latitude, *in.Longitude
		if lv >= -90 && lv <= 90 && gv >= -180 && gv <= 180 && (lv != 0 || gv != 0) {
			latVal, lngVal := lv, gv
			lat, lng = &latVal, &lngVal
		}
	}

	return NormalizedEvent{
		EventID:        idgen.MustNewV7(),
		WebsiteID:      in.WebsiteID,
		SaltPeriod:     saltPeriod,
		SessionID:      sessionID,
		VisitID:        visitID,
		EventType:      eventType,
		URLPath:        urlPath,
		URLQuery:       urlQuery,
		ReferrerPath:   refPath,
		ReferrerQuery:  refQuery,
		ReferrerDomain: refDomain,
		PageTitle:      truncate(strings.TrimSpace(in.Title), maxTitleLen),
		Hostname:       truncate(strings.ToLower(strings.TrimSpace(in.Hostname)), maxHostnameLen),
		Browser:        browser,
		OS:             osName,
		Device:         device,
		Screen:         truncate(strings.TrimSpace(in.Screen), 20),
		Language:       truncate(strings.TrimSpace(in.Language), 35),
		Country:        country,
		Region:         region,
		City:           city,
		Latitude:       lat,
		Longitude:      lng,
		UTMSource:      utmSource,
		UTMMedium:      utmMedium,
		UTMCampaign:    utmCampaign,
		EventName:      eventName,
		Props:          cleanProps,
		CreatedAt:      eventTime,
	}, nil
}

// MonthSaltPeriod 返回事件时间对应的月轮换盐周期（UTC 当月 1 日零点）。
func MonthSaltPeriod(ts time.Time) time.Time {
	u := ts.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// DeriveSessionID 生成无 Cookie 隐私友好确定性会话 UUIDv5，不落库原始 IP。
func DeriveSessionID(websiteID uuid.UUID, ip, ua string, saltPeriod time.Time, salt string) uuid.UUID {
	seed := websiteID.String() + "|" + strings.TrimSpace(ip) + "|" + strings.TrimSpace(ua) + "|" + saltPeriod.Format("2006-01") + "|" + salt
	return uuid.NewSHA1(umamiNamespaceUUID, []byte(seed))
}

// DeriveVisitID 按小时窗口派生确定性访次 UUIDv5。
func DeriveVisitID(sessionID uuid.UUID, ts time.Time) uuid.UUID {
	seed := sessionID.String() + "|" + ts.UTC().Truncate(time.Hour).Format(time.RFC3339)
	return uuid.NewSHA1(umamiNamespaceUUID, []byte(seed))
}

// IsBotUserAgent 识别常见爬虫与无头自动化特征，减少垃圾流量污染分析基数。
func IsBotUserAgent(ua string) bool {
	if strings.TrimSpace(ua) == "" {
		return true
	}
	lower := strings.ToLower(ua)
	signatures := []string{
		"bot", "spider", "crawl", "slurp", "mediapartners",
		"headlesschrome", "lighthouse", "bingpreview", "facebookexternalhit",
		"curl/", "wget/", "python-requests", "go-http-client",
	}
	for _, sig := range signatures {
		if strings.Contains(lower, sig) {
			return true
		}
	}
	return false
}

func validateAndEnrichProps(raw json.RawMessage, tag, identityID string) (json.RawMessage, error) {
	clean, err := validateProps(raw)
	if err != nil {
		return nil, err
	}
	cleanTag := truncate(strings.TrimSpace(tag), 50)
	cleanID := truncate(strings.TrimSpace(identityID), 128)
	if cleanTag == "" && cleanID == "" {
		return clean, nil
	}

	obj := make(map[string]any, 4)
	if len(clean) > 0 {
		if err := json.Unmarshal(clean, &obj); err != nil {
			return nil, ErrInvalidProps
		}
	}
	if cleanTag != "" {
		if _, exists := obj["tag"]; !exists {
			obj["tag"] = cleanTag
		}
	}
	if cleanID != "" {
		if _, exists := obj["distinct_id"]; !exists {
			obj["distinct_id"] = cleanID
		}
	}
	encoded, err := json.Marshal(obj)
	if err != nil || len(encoded) > maxPropsBytes {
		return nil, ErrInvalidProps
	}
	return json.RawMessage(encoded), nil
}

func validateProps(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if len(trimmed) > maxPropsBytes {
		return nil, ErrInvalidProps
	}
	if !strings.HasPrefix(trimmed, "{") || !json.Valid([]byte(trimmed)) {
		return nil, ErrInvalidProps
	}
	return json.RawMessage(trimmed), nil
}

func parseURLAndUTM(raw string) (path, query, utmSource, utmMedium, utmCampaign string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Path == "" {
		return "/", "", "", "", ""
	}
	path = truncate(u.Path, maxPathLen)
	query = truncate(u.RawQuery, maxPathLen)
	q := u.Query()
	utmSource = truncate(q.Get("utm_source"), 255)
	utmMedium = truncate(q.Get("utm_medium"), 255)
	utmCampaign = truncate(q.Get("utm_campaign"), 255)
	return path, query, utmSource, utmMedium, utmCampaign
}

func parseReferrer(raw, siteHost string) (domain, path, query string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", "", ""
	}
	host := strings.ToLower(u.Hostname())
	// 同域来源不计作外部引荐域名。
	if strings.EqualFold(host, strings.TrimSpace(siteHost)) {
		return "", "", ""
	}
	return truncate(host, maxPathLen), truncate(u.Path, maxPathLen), truncate(u.RawQuery, maxPathLen)
}

func parseUserAgent(ua string) (browser, osName, device string) {
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "edg/"):
		browser = "edge-chromium"
	case strings.Contains(lower, "firefox/"):
		browser = "firefox"
	case strings.Contains(lower, "chrome/") && !strings.Contains(lower, "edg/"):
		browser = "chrome"
	case strings.Contains(lower, "safari/") && !strings.Contains(lower, "chrome/"):
		browser = "safari"
	default:
		browser = "other"
	}

	switch {
	case strings.Contains(lower, "iphone") || strings.Contains(lower, "ipad"):
		osName = "iOS"
	case strings.Contains(lower, "android"):
		osName = "Android OS"
	case strings.Contains(lower, "mac os x"):
		osName = "Mac OS"
	case strings.Contains(lower, "windows"):
		osName = "Windows"
	case strings.Contains(lower, "linux"):
		osName = "Linux"
	default:
		osName = "other"
	}

	switch {
	case strings.Contains(lower, "ipad") || strings.Contains(lower, "tablet"):
		device = "tablet"
	case strings.Contains(lower, "mobile") || strings.Contains(lower, "iphone"):
		device = "mobile"
	default:
		device = "desktop"
	}
	return browser, osName, device
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
