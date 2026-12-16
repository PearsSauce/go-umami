package clientinfo

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// umamiNamespaceUUID 用于派生无 Cookie 确定性会话与访次 UUIDv5，不落库任何原始 IP。
var umamiNamespaceUUID = uuid.MustParse("7a6d4954-2e91-4d39-9d51-29a6f6b40111")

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

// ParseUserAgent 从浏览器 User-Agent 中提取规范化浏览器、操作系统与设备类型。
func ParseUserAgent(ua string) (browser, osName, device string) {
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
