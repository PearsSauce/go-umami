package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	RefreshInterval = 15 * time.Second

	KeyAllowPublicRegistration   = "allow_public_registration"
	KeyDefaultDataRetentionDays  = "default_data_retention_days"
	KeyMaxEventsPerMinutePerSite = "max_events_per_minute_per_site"
	KeyAllowedWebhookDomains     = "allowed_webhook_domains"
	KeyRequireStepUpAdminWrites  = "require_step_up_for_admin_writes"
	KeySiteName                  = "site_name"
	KeySiteSubtitle              = "site_subtitle"
	KeySiteLogoURL               = "site_logo_url"
	KeySiteFaviconURL            = "site_favicon_url"
	KeySiteURL                   = "site_url"
	KeyFooterCopyright           = "footer_copyright"
	KeyICPBeian                  = "icp_beian"
	KeyPublicSecurityBeian       = "public_security_beian"
	KeyLoginNotice               = "login_notice"
	KeyDefaultTimezone           = "default_timezone"
	KeyOIDCAutoProvision         = "oidc_auto_provision"
	KeyOIDCDefaultRole           = "oidc_default_role"
)

var (
	reHostname = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

	ErrAdminRequired       = errors.New("settings: admin role required")
	ErrConfirmRequired     = errors.New("settings: X-Umami-Confirm header mismatch")
	ErrStepUpRequired      = errors.New("settings: valid X-Umami-Step-Up ticket required")
	ErrInvalidSettingValue = errors.New("settings: invalid runtime setting value")
)

// RuntimeSettings 定义运营可动态修改的平台配置集合（规范 §11.1，与重启生效的 EnvConfig 严格二分）。
type RuntimeSettings struct {
	AllowPublicRegistration     bool      `json:"allow_public_registration"`
	DefaultDataRetentionDays    int       `json:"default_data_retention_days"`
	MaxEventsPerMinutePerSite   int       `json:"max_events_per_minute_per_site"`
	AllowedWebhookDomains       []string  `json:"allowed_webhook_domains"`
	RequireStepUpForAdminWrites bool      `json:"require_step_up_for_admin_writes"`
	SiteName                    string    `json:"site_name"`
	SiteSubtitle                string    `json:"site_subtitle"`
	SiteLogoURL                 string    `json:"site_logo_url"`
	SiteFaviconURL              string    `json:"site_favicon_url"`
	SiteURL                     string    `json:"site_url"`
	FooterCopyright             string    `json:"footer_copyright"`
	ICPBeian                    string    `json:"icp_beian"`
	PublicSecurityBeian         string    `json:"public_security_beian"`
	LoginNotice                 string    `json:"login_notice"`
	DefaultTimezone             string    `json:"default_timezone"`
	OIDCAutoProvision           bool      `json:"oidc_auto_provision"`
	OIDCDefaultRole             string    `json:"oidc_default_role"`
	UpdatedAt                   time.Time `json:"updated_at"`
}

// PublicSiteSettings 仅包含可向未登录访客公开展示的站点品牌与合规页脚元数据，严禁包含任何运维或安全策略字段。
type PublicSiteSettings struct {
	SiteName            string `json:"site_name"`
	SiteSubtitle        string `json:"site_subtitle"`
	SiteLogoURL         string `json:"site_logo_url"`
	SiteFaviconURL      string `json:"site_favicon_url"`
	SiteURL             string `json:"site_url"`
	FooterCopyright     string `json:"footer_copyright"`
	ICPBeian            string `json:"icp_beian"`
	PublicSecurityBeian string `json:"public_security_beian"`
	LoginNotice         string `json:"login_notice"`
	DefaultTimezone     string `json:"default_timezone"`
	DemoMode            bool   `json:"demo_mode"`
}

// PublicView 从完整运行时配置投影出脱敏的公开站点元数据。
func (r RuntimeSettings) PublicView(demoMode bool) PublicSiteSettings {
	name := strings.TrimSpace(r.SiteName)
	if name == "" {
		name = "Umami"
	}
	tz := strings.TrimSpace(r.DefaultTimezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	return PublicSiteSettings{
		SiteName:            name,
		SiteSubtitle:        strings.TrimSpace(r.SiteSubtitle),
		SiteLogoURL:         strings.TrimSpace(r.SiteLogoURL),
		SiteFaviconURL:      strings.TrimSpace(r.SiteFaviconURL),
		SiteURL:             strings.TrimRight(strings.TrimSpace(r.SiteURL), "/"),
		FooterCopyright:     strings.TrimSpace(r.FooterCopyright),
		ICPBeian:            strings.TrimSpace(r.ICPBeian),
		PublicSecurityBeian: strings.TrimSpace(r.PublicSecurityBeian),
		LoginNotice:         strings.TrimSpace(r.LoginNotice),
		DefaultTimezone:     tz,
		DemoMode:            demoMode,
	}
}

// SettingRow 表示 platform_settings 单行键值持久化记录。
type SettingRow struct {
	Key         string
	ValueJSON   []byte
	Description string
	UpdatedAt   time.Time
}

// DefaultRuntimeSettings 返回建仓安全默认值。
func DefaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		AllowPublicRegistration:     false,
		DefaultDataRetentionDays:    365,
		MaxEventsPerMinutePerSite:   60000,
		AllowedWebhookDomains:       []string{},
		RequireStepUpForAdminWrites: false,
		SiteName:                    "Umami",
		SiteSubtitle:                "",
		SiteLogoURL:                 "",
		SiteFaviconURL:              "",
		SiteURL:                     "",
		FooterCopyright:             "",
		ICPBeian:                    "",
		PublicSecurityBeian:         "",
		LoginNotice:                 "",
		DefaultTimezone:             "Asia/Shanghai",
		OIDCAutoProvision:           true,
		OIDCDefaultRole:             "user",
	}
}

func validateSafeAssetURL(raw string, maxLen int) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxLen || strings.ContainsAny(trimmed, "\r\n\t\"'<>` ") {
		return "", ErrInvalidSettingValue
	}
	// 允许站内相对路径（以单斜杠开头，拒绝协议相对 //evil.com）。
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		return trimmed, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", ErrInvalidSettingValue
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", ErrInvalidSettingValue
	}
	return trimmed, nil
}

func validateSafeSiteURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 256 || strings.ContainsAny(trimmed, "\r\n\t\"'<>` ") {
		return "", ErrInvalidSettingValue
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrInvalidSettingValue
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", ErrInvalidSettingValue
	}
	return trimmed, nil
}

// ValidateRuntimeSettings 强校运营配置合法区间、品牌字段长度与安全协议白名单及 Webhook 防 SSRF 白名单。
func ValidateRuntimeSettings(in RuntimeSettings) (RuntimeSettings, error) {
	if in.DefaultDataRetentionDays < 7 || in.DefaultDataRetentionDays > 3650 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if in.MaxEventsPerMinutePerSite < 100 || in.MaxEventsPerMinutePerSite > 5_000_000 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if len(in.AllowedWebhookDomains) > 32 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}

	in.SiteName = strings.TrimSpace(in.SiteName)
	if in.SiteName == "" {
		in.SiteName = "Umami"
	}
	if utf8.RuneCountInString(in.SiteName) > 64 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	in.SiteSubtitle = strings.TrimSpace(in.SiteSubtitle)
	if utf8.RuneCountInString(in.SiteSubtitle) > 160 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	var err error
	if in.SiteLogoURL, err = validateSafeAssetURL(in.SiteLogoURL, 512); err != nil {
		return RuntimeSettings{}, err
	}
	if in.SiteFaviconURL, err = validateSafeAssetURL(in.SiteFaviconURL, 512); err != nil {
		return RuntimeSettings{}, err
	}
	if in.SiteURL, err = validateSafeSiteURL(in.SiteURL); err != nil {
		return RuntimeSettings{}, err
	}
	in.FooterCopyright = strings.TrimSpace(in.FooterCopyright)
	if utf8.RuneCountInString(in.FooterCopyright) > 160 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	in.ICPBeian = strings.TrimSpace(in.ICPBeian)
	if utf8.RuneCountInString(in.ICPBeian) > 64 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	in.PublicSecurityBeian = strings.TrimSpace(in.PublicSecurityBeian)
	if utf8.RuneCountInString(in.PublicSecurityBeian) > 64 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	in.LoginNotice = strings.TrimSpace(in.LoginNotice)
	if utf8.RuneCountInString(in.LoginNotice) > 300 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}

	in.DefaultTimezone = strings.TrimSpace(in.DefaultTimezone)
	if in.DefaultTimezone == "" {
		in.DefaultTimezone = "Asia/Shanghai"
	}
	if _, tzErr := time.LoadLocation(in.DefaultTimezone); tzErr != nil {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}

	in.OIDCDefaultRole = strings.ToLower(strings.TrimSpace(in.OIDCDefaultRole))
	if in.OIDCDefaultRole == "" {
		in.OIDCDefaultRole = "user"
	}
	if in.OIDCDefaultRole != "user" && in.OIDCDefaultRole != "view-only" {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}

	seen := make(map[string]bool, len(in.AllowedWebhookDomains))
	cleanDomains := make([]string, 0, len(in.AllowedWebhookDomains))
	for _, raw := range in.AllowedWebhookDomains {
		host := strings.ToLower(strings.TrimSpace(raw))
		if host == "" {
			continue
		}
		// 严禁把回环地址、内网 IP 或元数据地址填入 Webhook 白名单，防止 SSRF。
		if host == "localhost" || strings.HasSuffix(host, ".local") || net.ParseIP(host) != nil {
			return RuntimeSettings{}, ErrInvalidSettingValue
		}
		if !reHostname.MatchString(host) {
			return RuntimeSettings{}, ErrInvalidSettingValue
		}
		if !seen[host] {
			seen[host] = true
			cleanDomains = append(cleanDomains, host)
		}
	}
	in.AllowedWebhookDomains = cleanDomains
	return in, nil
}

// MergeRows 将数据库键值记录折叠进默认值快照。
func MergeRows(rows []SettingRow) RuntimeSettings {
	cfg := DefaultRuntimeSettings()
	var latest time.Time
	for _, r := range rows {
		if r.UpdatedAt.After(latest) {
			latest = r.UpdatedAt
		}
		switch r.Key {
		case KeyAllowPublicRegistration:
			var v bool
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.AllowPublicRegistration = v
			}
		case KeyDefaultDataRetentionDays:
			var v int
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.DefaultDataRetentionDays = v
			}
		case KeyMaxEventsPerMinutePerSite:
			var v int
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.MaxEventsPerMinutePerSite = v
			}
		case KeyAllowedWebhookDomains:
			var v []string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.AllowedWebhookDomains = v
			}
		case KeyRequireStepUpAdminWrites:
			var v bool
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.RequireStepUpForAdminWrites = v
			}
		case KeySiteName:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil && strings.TrimSpace(v) != "" {
				cfg.SiteName = strings.TrimSpace(v)
			}
		case KeySiteSubtitle:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.SiteSubtitle = strings.TrimSpace(v)
			}
		case KeySiteLogoURL:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.SiteLogoURL = strings.TrimSpace(v)
			}
		case KeySiteFaviconURL:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.SiteFaviconURL = strings.TrimSpace(v)
			}
		case KeySiteURL:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.SiteURL = strings.TrimRight(strings.TrimSpace(v), "/")
			}
		case KeyFooterCopyright:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.FooterCopyright = strings.TrimSpace(v)
			}
		case KeyICPBeian:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.ICPBeian = strings.TrimSpace(v)
			}
		case KeyPublicSecurityBeian:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.PublicSecurityBeian = strings.TrimSpace(v)
			}
		case KeyLoginNotice:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.LoginNotice = strings.TrimSpace(v)
			}
		case KeyDefaultTimezone:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil && strings.TrimSpace(v) != "" {
				cfg.DefaultTimezone = strings.TrimSpace(v)
			}
		case KeyOIDCAutoProvision:
			var v bool
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.OIDCAutoProvision = v
			}
		case KeyOIDCDefaultRole:
			var v string
			if json.Unmarshal(r.ValueJSON, &v) == nil && (v == "user" || v == "view-only") {
				cfg.OIDCDefaultRole = v
			}
		}
	}
	cfg.UpdatedAt = latest
	return cfg
}

// ToRows 将结构化运行配置序列化为受控键值表项。
func ToRows(cfg RuntimeSettings, now time.Time) ([]SettingRow, error) {
	items := []struct {
		key  string
		desc string
		val  any
	}{
		{KeyAllowPublicRegistration, "是否开放自助注册", cfg.AllowPublicRegistration},
		{KeyDefaultDataRetentionDays, "默认事件数据保留天数（7..3650）", cfg.DefaultDataRetentionDays},
		{KeyMaxEventsPerMinutePerSite, "单站点每分钟事件采集上限", cfg.MaxEventsPerMinutePerSite},
		{KeyAllowedWebhookDomains, "允许外发 Webhook 的公网域名白名单", cfg.AllowedWebhookDomains},
		{KeyRequireStepUpAdminWrites, "已启用 2FA 的管理员修改平台配置时是否强制二次确认票", cfg.RequireStepUpForAdminWrites},
		{KeySiteName, "网站品牌名称", cfg.SiteName},
		{KeySiteSubtitle, "网站副标题与分享页默认简介", cfg.SiteSubtitle},
		{KeySiteLogoURL, "自定义网站 Logo 地址", cfg.SiteLogoURL},
		{KeySiteFaviconURL, "自定义网站 Favicon 地址", cfg.SiteFaviconURL},
		{KeySiteURL, "站点规范公网访问地址", cfg.SiteURL},
		{KeyFooterCopyright, "页脚版权声明文案", cfg.FooterCopyright},
		{KeyICPBeian, "ICP 备案号", cfg.ICPBeian},
		{KeyPublicSecurityBeian, "公安网备号", cfg.PublicSecurityBeian},
		{KeyLoginNotice, "登录页公告提示文案", cfg.LoginNotice},
		{KeyDefaultTimezone, "新建站点默认主报表 IANA 时区", cfg.DefaultTimezone},
		{KeyOIDCAutoProvision, "是否允许青桔通行证首次登录自动建号", cfg.OIDCAutoProvision},
		{KeyOIDCDefaultRole, "青桔通行证自动建号默认角色（user 或 view-only）", cfg.OIDCDefaultRole},
	}
	out := make([]SettingRow, 0, len(items))
	for _, it := range items {
		raw, err := json.Marshal(it.val)
		if err != nil {
			return nil, err
		}
		out = append(out, SettingRow{
			Key:         it.key,
			ValueJSON:   raw,
			Description: it.desc,
			UpdatedAt:   now.UTC(),
		})
	}
	return out, nil
}

// StepUpVerifier 是 platform.settings 向 iam.security 声明的二次确认窄口（通则 §1.8）。
type StepUpVerifier interface {
	HasActive2FA(ctx context.Context, userID uuid.UUID) (bool, error)
	ConsumeStepUp(ctx context.Context, userID uuid.UUID, scene, rawTicket string, now time.Time) (bool, error)
}

// Repository 定义 platform.settings 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	ListAllSettings(ctx context.Context) ([]SettingRow, error)
	UpsertSettings(ctx context.Context, rows []SettingRow) error
}

// RetentionGCReport 记录单次数据保留期后台清理的各域删除数量，供结构化日志与黄金测试断言。
type RetentionGCReport struct {
	Cutoff         time.Time
	EventsDeleted  int64
	RollupsDeleted int64
	TelemetryRows  int64
	VitalsRows     int64
}

// RetentionPurger 是 platform.settings 声明的数据保留期清理跨域窄口（通则 §1.8）。
// 实现由组合根按座开启独立短事务清理过期行。
type RetentionPurger interface {
	RunRetentionPurge(ctx context.Context, cutoff time.Time) (RetentionGCReport, error)
}
