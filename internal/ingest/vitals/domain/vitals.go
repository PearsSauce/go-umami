package domain

import (
	"errors"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	// MaxVitalsPayloadBytes 约束泳道 1 扩展性能指标单次上报上限为 32 KiB。
	MaxVitalsPayloadBytes = 32 << 10
	// MaxVitalsPerRequest 约束单次批量上报不超过 20 个指标样本。
	MaxVitalsPerRequest = 20
)

var (
	ErrPayloadTooLarge = errors.New("vitals: payload exceeds 32 KiB limit")
	ErrInvalidPayload  = errors.New("vitals: invalid web vitals payload")
	ErrUnsupportedName = errors.New("vitals: unsupported metric name")
	ErrInvalidValue    = errors.New("vitals: invalid or out-of-range metric value")
	ErrUnknownWebsite  = errors.New("vitals: website not found")
	ErrRateLimited     = errors.New("vitals: rate limit exceeded")
)

// VitalInput 表示浏览器端上报的单条 Core Web Vitals 样本。
type VitalInput struct {
	WebsiteID      uuid.UUID
	SessionID      uuid.UUID
	URLPath        string
	MetricName     string
	MetricValue    float64
	NavigationType string
	Device         string
	Browser        string
	CreatedAt      time.Time
}

// VitalRecord 表示经服务端权威评级与范围护栏校验后的可落库 CWV 记录。
type VitalRecord struct {
	ID             uuid.UUID
	WebsiteID      uuid.UUID
	SessionID      uuid.UUID
	URLPath        string
	MetricName     string
	MetricValue    float64
	Rating         string
	NavigationType string
	Device         string
	Browser        string
	CreatedAt      time.Time
	ReceivedAt     time.Time
}

// ClassifyRating 按 Web Vitals 官方标准在服务端独立判定评级（good / needs-improvement / poor），
// 防止客户端篡改 rating 污染性能报表。
func ClassifyRating(metric string, value float64) (string, string, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return "", "", ErrInvalidValue
	}
	name := strings.ToUpper(strings.TrimSpace(metric))
	switch name {
	case "LCP":
		if value > 300000 {
			return "", "", ErrInvalidValue
		}
		if value <= 2500 {
			return name, "good", nil
		}
		if value <= 4000 {
			return name, "needs-improvement", nil
		}
		return name, "poor", nil
	case "INP":
		if value > 300000 {
			return "", "", ErrInvalidValue
		}
		if value <= 200 {
			return name, "good", nil
		}
		if value <= 500 {
			return name, "needs-improvement", nil
		}
		return name, "poor", nil
	case "CLS":
		if value > 100 {
			return "", "", ErrInvalidValue
		}
		if value <= 0.1 {
			return name, "good", nil
		}
		if value <= 0.25 {
			return name, "needs-improvement", nil
		}
		return name, "poor", nil
	case "FCP":
		if value > 300000 {
			return "", "", ErrInvalidValue
		}
		if value <= 1800 {
			return name, "good", nil
		}
		if value <= 3000 {
			return name, "needs-improvement", nil
		}
		return name, "poor", nil
	case "TTFB":
		if value > 300000 {
			return "", "", ErrInvalidValue
		}
		if value <= 800 {
			return name, "good", nil
		}
		if value <= 1800 {
			return name, "needs-improvement", nil
		}
		return name, "poor", nil
	default:
		return "", "", ErrUnsupportedName
	}
}

// BuildVitalRecord 校验单条 Core Web Vitals 样本并计算服务端权威评级。
func BuildVitalRecord(in VitalInput, now time.Time) (VitalRecord, error) {
	if in.WebsiteID == uuid.Nil {
		return VitalRecord{}, ErrInvalidPayload
	}
	name, rating, err := ClassifyRating(in.MetricName, in.MetricValue)
	if err != nil {
		return VitalRecord{}, err
	}
	sessID := in.SessionID
	if sessID == uuid.Nil {
		sessID = idgen.MustNewV7()
	}
	createdAt := in.CreatedAt.UTC()
	if createdAt.IsZero() || createdAt.After(now.UTC().Add(5*time.Minute)) || createdAt.Before(now.UTC().Add(-30*24*time.Hour)) {
		createdAt = now.UTC()
	}
	navType := strings.ToLower(strings.TrimSpace(in.NavigationType))
	switch navType {
	case "navigate", "reload", "back-forward", "back_forward", "prerender":
	default:
		navType = "navigate"
	}
	device := strings.ToLower(strings.TrimSpace(in.Device))
	switch device {
	case "desktop", "mobile", "tablet", "laptop":
	default:
		device = "desktop"
	}
	browser := strings.TrimSpace(in.Browser)
	if len(browser) > 64 {
		browser = browser[:64]
	}

	return VitalRecord{
		ID:             idgen.MustNewV7(),
		WebsiteID:      in.WebsiteID,
		SessionID:      sessID,
		URLPath:        normalizeURLPath(in.URLPath),
		MetricName:     name,
		MetricValue:    in.MetricValue,
		Rating:         rating,
		NavigationType: navType,
		Device:         device,
		Browser:        browser,
		CreatedAt:      createdAt,
		ReceivedAt:     now.UTC(),
	}, nil
}

func normalizeURLPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/"
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		if parsed, err := url.Parse(raw); err == nil && parsed.Path != "" {
			raw = parsed.Path
		}
	}
	if idx := strings.IndexAny(raw, "?#"); idx >= 0 {
		raw = raw[:idx]
	}
	if raw == "" {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	if len(raw) > 512 {
		return raw[:512]
	}
	return raw
}
