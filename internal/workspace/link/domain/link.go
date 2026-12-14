package domain

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	KindLink  = "link"
	KindPixel = "pixel"
)

// TransparentGIF1x1 为标准 43 字节 1×1 透明 GIF 静态字节序列，供 /p/:slug 像素追踪零分配返回。
var TransparentGIF1x1 = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00,
	0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00,
	0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00,
	0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
	0x01, 0x00, 0x3b,
}

var (
	reValidSlug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{2,47}$`)

	ErrWebsiteNotFound  = errors.New("link: website not found")
	ErrWebsiteForbidden = errors.New("link: website access forbidden")
	ErrLinkNotFound     = errors.New("link: short link or pixel not found")
	ErrSlugConflict     = errors.New("link: slug already exists")
	ErrInvalidKind      = errors.New("link: kind must be link or pixel")
	ErrInvalidName      = errors.New("link: invalid name")
	ErrInvalidSlug      = errors.New("link: slug must match [a-zA-Z0-9][a-zA-Z0-9_-]{2,47}")
	ErrInvalidTargetURL = errors.New("link: target_url must be absolute http or https URL")
)

// AccessLevel 描述当前操作者对目标站点的权限等级。
type AccessLevel int

const (
	AccessNone AccessLevel = iota
	AccessRead
	AccessWrite
)

// Link 表示站点下的短链（/q/:slug）或追踪像素（/p/:slug）聚合根。
type Link struct {
	ID        uuid.UUID `json:"id"`
	WebsiteID uuid.UUID `json:"website_id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	TargetURL string    `json:"target_url"`
	Enabled   bool      `json:"enabled"`
	HitCount  int64     `json:"hit_count"`
	CreatedBy uuid.UUID `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LinkHit 表示单次短链跳转或像素加载留痕。
type LinkHit struct {
	ID             uuid.UUID `json:"id"`
	LinkID         uuid.UUID `json:"link_id"`
	WebsiteID      uuid.UUID `json:"website_id"`
	ReferrerDomain string    `json:"referrer_domain"`
	UserAgent      string    `json:"user_agent"`
	CreatedAt      time.Time `json:"created_at"`
}

// ValidateKind 校验类型白名单（link 或 pixel）。
func ValidateKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case KindLink:
		return KindLink, nil
	case KindPixel:
		return KindPixel, nil
	default:
		return "", ErrInvalidKind
	}
}

// ValidateName 校验短链或像素显示名称。
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 120 {
		return "", ErrInvalidName
	}
	return name, nil
}

// ValidateOrGenerateSlug 校验自定义短码或生成 8 位加密随机短码。
func ValidateOrGenerateSlug(raw string) (string, error) {
	slug := strings.TrimSpace(raw)
	if slug == "" {
		return GenerateSlug()
	}
	if !reValidSlug.MatchString(slug) {
		return "", ErrInvalidSlug
	}
	return slug, nil
}

// GenerateSlug 生成 8 位小写字母数字短码，使用 crypto/rand 避免可预测遍历。
func GenerateSlug() (string, error) {
	var buf [5]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf[:])), nil
}

// ValidateTargetURL 严防开放重定向 XSS：短链仅允许绝对 http/https 且携带合法 Host，拒绝 javascript:/data:/协议相对路径。
func ValidateTargetURL(kind, raw string) (string, error) {
	target := strings.TrimSpace(raw)
	if kind == KindPixel {
		return "", nil
	}
	if target == "" || len(target) > 2048 || strings.HasPrefix(target, "//") {
		return "", ErrInvalidTargetURL
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return "", ErrInvalidTargetURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return "", ErrInvalidTargetURL
	}
	return parsed.String(), nil
}

// ExtractReferrerDomain 从 Referer 请求头提取小写主机名用于命中留痕。
func ExtractReferrerDomain(rawReferer string) string {
	ref := strings.TrimSpace(rawReferer)
	if ref == "" {
		return ""
	}
	parsed, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if len(host) > 128 {
		return host[:128]
	}
	return host
}
