package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	// MaxErrorPayloadBytes 约束泳道 3 单次错误上报请求体上限为 64 KiB，避免错误风暴撑爆内存队列。
	MaxErrorPayloadBytes = 64 << 10
	MaxMessageLength     = 2048
	MaxStackLength       = 16384
	maxStackFrames       = 8
	maxMetadataBytes     = 8192
)

var (
	ErrPayloadTooLarge = errors.New("telemetry: payload exceeds 64 KiB limit")
	ErrInvalidPayload  = errors.New("telemetry: invalid error payload")
	ErrUnknownWebsite  = errors.New("telemetry: website not found")
	ErrRateLimited     = errors.New("telemetry: website error rate limit exceeded")
	ErrInvalidStatus   = errors.New("telemetry: invalid issue status")
	ErrIssueNotFound   = errors.New("telemetry: error issue not found")
)

// 全部正则均为 Go RE2 线性时间表达式，严禁回溯嵌套量词（规范 §2.1 & §8.1）。
var (
	reUUID        = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reHexAddr     = regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`)
	reQueryHash   = regexp.MustCompile(`[?#][^\s)\]:]+`)
	reBuildHashJS = regexp.MustCompile(`([.-])[0-9a-fA-F]{6,32}(\.(?:m?js|cjs|css))`)
	reLineCol     = regexp.MustCompile(`:\d+:\d+`)
	reLongDigits  = regexp.MustCompile(`\b\d{4,}\b`)
	reMultiSpaces = regexp.MustCompile(`\s+`)
)

// ErrorInput 表示公开采集口收到的单条客户端异常原始载荷。
type ErrorInput struct {
	WebsiteID   uuid.UUID
	SessionID   uuid.UUID
	URLPath     string
	Name        string
	Message     string
	Stack       string
	Release     string
	Environment string
	Browser     string
	OS          string
	Device      string
	Metadata    json.RawMessage
	OccurredAt  time.Time
}

// ErrorRecord 表示经过 RE2 归一化、截断保护与指纹计算后的可落库错误事件。
type ErrorRecord struct {
	ID              uuid.UUID
	WebsiteID       uuid.UUID
	SessionID       uuid.UUID
	Fingerprint     string
	URLPath         string
	Name            string
	Message         string
	NormalizedMsg   string
	RawStack        string
	NormalizedStack string
	Release         string
	Environment     string
	Browser         string
	OS              string
	Device          string
	Metadata        []byte
	OccurredAt      time.Time
	ReceivedAt      time.Time
}

// ErrorIssue 表示按 (website_id, fingerprint) 聚类的错误问题聚合根。
type ErrorIssue struct {
	ID              uuid.UUID
	WebsiteID       uuid.UUID
	Fingerprint     string
	Name            string
	Message         string
	NormalizedStack string
	Status          string
	Occurrences     int64
	FirstSeenAt     time.Time
	LastSeenAt      time.Time
	LastURLPath     string
	LastRelease     string
}

// NormalizeMessage 剥离消息中的动态 UUID、十六进制地址与长数字标识，防止同一缺陷裂变为海量孤立 Issue。
func NormalizeMessage(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > MaxMessageLength {
		s = s[:MaxMessageLength]
	}
	s = reUUID.ReplaceAllString(s, "<uuid>")
	s = reHexAddr.ReplaceAllString(s, "<hex>")
	s = reLongDigits.ReplaceAllString(s, "<num>")
	s = reMultiSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// NormalizeStack 使用 Go RE2 对浏览器堆栈去噪：抹平构建哈希、查询参数与动态行列号，仅保留前 8 帧。
func NormalizeStack(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) > MaxStackLength {
		s = s[:MaxStackLength]
	}
	lines := strings.Split(s, "\n")
	frames := make([]string, 0, maxStackFrames)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		trimmed = reQueryHash.ReplaceAllString(trimmed, "")
		trimmed = reBuildHashJS.ReplaceAllString(trimmed, "$1<hash>$2")
		trimmed = reLineCol.ReplaceAllString(trimmed, ":<line>:<col>")
		trimmed = reUUID.ReplaceAllString(trimmed, "<uuid>")
		trimmed = reHexAddr.ReplaceAllString(trimmed, "<hex>")
		trimmed = reMultiSpaces.ReplaceAllString(trimmed, " ")
		frames = append(frames, trimmed)
		if len(frames) >= maxStackFrames {
			break
		}
	}
	return strings.Join(frames, "\n")
}

// ComputeFingerprint 基于异常类型、归一化消息与归一化堆栈生成稳定的 SHA-256 指纹。
func ComputeFingerprint(name, normalizedMsg, normalizedStack string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strings.TrimSpace(name)))
	_, _ = h.Write([]byte{'\n'})
	_, _ = h.Write([]byte(normalizedMsg))
	_, _ = h.Write([]byte{'\n'})
	_, _ = h.Write([]byte(normalizedStack))
	return hex.EncodeToString(h.Sum(nil))
}

// BuildErrorRecord 校验、截断并归一化单条错误上报。
func BuildErrorRecord(in ErrorInput, now time.Time) (ErrorRecord, error) {
	if in.WebsiteID == uuid.Nil {
		return ErrorRecord{}, ErrInvalidPayload
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Error"
	}
	if len(name) > 128 {
		name = name[:128]
	}
	rawMsg := strings.TrimSpace(in.Message)
	if rawMsg == "" && strings.TrimSpace(in.Stack) == "" {
		return ErrorRecord{}, ErrInvalidPayload
	}
	if len(rawMsg) > MaxMessageLength {
		rawMsg = rawMsg[:MaxMessageLength]
	}
	rawStack := strings.TrimSpace(in.Stack)
	if len(rawStack) > MaxStackLength {
		rawStack = rawStack[:MaxStackLength]
	}
	normMsg := NormalizeMessage(rawMsg)
	normStack := NormalizeStack(rawStack)
	fp := ComputeFingerprint(name, normMsg, normStack)

	sessID := in.SessionID
	if sessID == uuid.Nil {
		sessID = idgen.MustNewV7()
	}
	occurredAt := in.OccurredAt.UTC()
	if occurredAt.IsZero() || occurredAt.After(now.UTC().Add(5*time.Minute)) || occurredAt.Before(now.UTC().Add(-30*24*time.Hour)) {
		occurredAt = now.UTC()
	}

	env := strings.TrimSpace(in.Environment)
	if env == "" {
		env = "production"
	}
	if len(env) > 64 {
		env = env[:64]
	}

	meta := []byte("{}")
	if len(in.Metadata) > 0 && len(in.Metadata) <= maxMetadataBytes && json.Valid(in.Metadata) {
		meta = append([]byte(nil), in.Metadata...)
	}

	return ErrorRecord{
		ID:              idgen.MustNewV7(),
		WebsiteID:       in.WebsiteID,
		SessionID:       sessID,
		Fingerprint:     fp,
		URLPath:         normalizeURLPath(in.URLPath),
		Name:            name,
		Message:         rawMsg,
		NormalizedMsg:   normMsg,
		RawStack:        rawStack,
		NormalizedStack: normStack,
		Release:         truncateString(strings.TrimSpace(in.Release), 128),
		Environment:     env,
		Browser:         truncateString(strings.TrimSpace(in.Browser), 64),
		OS:              truncateString(strings.TrimSpace(in.OS), 64),
		Device:          truncateString(strings.TrimSpace(in.Device), 32),
		Metadata:        meta,
		OccurredAt:      occurredAt,
		ReceivedAt:      now.UTC(),
	}, nil
}

// ValidateStatus 校验错误问题状态白名单。
func ValidateStatus(status string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "open", "resolved", "ignored":
		return strings.ToLower(strings.TrimSpace(status)), nil
	default:
		return "", ErrInvalidStatus
	}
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
	return truncateString(raw, 512)
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

// TokenBucketLimiter 按 website_id 实施泳道 3 内存令牌桶限流（规范 §2.1 & §9.2），防止前端死循环报错击穿数据库。
type TokenBucketLimiter struct {
	mu         sync.Mutex
	ratePerSec float64
	burst      float64
	buckets    map[uuid.UUID]*tokenBucket
}

type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
}

func NewTokenBucketLimiter(ratePerSec, burst float64) *TokenBucketLimiter {
	if ratePerSec <= 0 {
		ratePerSec = 20
	}
	if burst < 1 {
		burst = 60
	}
	return &TokenBucketLimiter{
		ratePerSec: ratePerSec,
		burst:      burst,
		buckets:    make(map[uuid.UUID]*tokenBucket),
	}
}

// Allow 判断目标站点在当前时刻是否仍有可用错误上报令牌；采用传入时钟以便零睡眠单测。
func (l *TokenBucketLimiter) Allow(websiteID uuid.UUID, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[websiteID]
	if !ok {
		l.buckets[websiteID] = &tokenBucket{
			tokens:     l.burst - 1,
			lastRefill: now,
		}
		return true
	}

	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.ratePerSec
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.lastRefill = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
