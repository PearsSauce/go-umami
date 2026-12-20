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
	KeySummaryDataRetentionDays  = "summary_data_retention_days"
	KeyHourlySummaryRetentionDays = "hourly_summary_retention_days"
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
	SummaryDataRetentionDays    int       `json:"summary_data_retention_days"`
	HourlySummaryRetentionDays  int       `json:"hourly_summary_retention_days"`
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
		SummaryDataRetentionDays:    0,
		HourlySummaryRetentionDays:  730,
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
	if in.SummaryDataRetentionDays != 0 && (in.SummaryDataRetentionDays < in.DefaultDataRetentionDays || in.SummaryDataRetentionDays > 3650) {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if in.HourlySummaryRetentionDays != 0 && (in.HourlySummaryRetentionDays < 7 || in.HourlySummaryRetentionDays > 3650) {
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
		case KeySummaryDataRetentionDays:
			var v int
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.SummaryDataRetentionDays = v
			}
		case KeyHourlySummaryRetentionDays:
			var v int
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.HourlySummaryRetentionDays = v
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
		{KeyDefaultDataRetentionDays, "明细事件数据保留天数（7..3650）", cfg.DefaultDataRetentionDays},
		{KeySummaryDataRetentionDays, "按日总体 PUV 汇总保留天数（0 表示永久保留，非 0 时到期前先折叠进站点永久总计基线）", cfg.SummaryDataRetentionDays},
		{KeyHourlySummaryRetentionDays, "跨时区 UTC 小时位图保留天数（0 表示永久保留，推荐 730）", cfg.HourlySummaryRetentionDays},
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

// RetentionPolicy 描述由运行时配置派生的四层冷热保留截止水位（明细 / 90 天热维度 / 跨时区小时汇总 / 按日总览与永久基线）。
type RetentionPolicy struct {
	Now                   time.Time  `json:"now"`
	DetailRetentionDays   int        `json:"detail_retention_days"`
	DimRetentionDays      int        `json:"dim_retention_days"`
	HourlyRetentionDays   int        `json:"hourly_summary_retention_days"`
	SummaryRetentionDays  int        `json:"summary_data_retention_days"`
	DetailCutoff          time.Time  `json:"detail_cutoff"`
	DimCutoff             time.Time  `json:"dim_cutoff"`
	SessionSaltCutoff     time.Time  `json:"session_salt_cutoff"`
	HourlyCutoff          *time.Time `json:"hourly_cutoff,omitempty"`
	SummaryLocalDayCutoff *time.Time `json:"summary_local_day_cutoff,omitempty"`
}

// BuildRetentionPolicy 按四层冷热模型计算各表安全清理水位：
//   - 维度小时位图仅服务近 90 天跨时区筛选，固定收敛为 min(detail_days, 90)；
//   - 月盐会话映射固定保留当月与前 2 个完整自然月，避免影响 30 天边缘时间窗去重；
//   - 按日总体 PUV 汇总设为 0 时永久保留；非 0 时加 1 天极端时区安全缓冲，到期前必须先折叠进永久总计基线。
func BuildRetentionPolicy(cfg RuntimeSettings, now time.Time) RetentionPolicy {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowUTC := now.UTC()
	detailDays := cfg.DefaultDataRetentionDays
	if detailDays < 7 || detailDays > 3650 {
		detailDays = DefaultRuntimeSettings().DefaultDataRetentionDays
	}
	dimDays := detailDays
	if dimDays > 90 {
		dimDays = 90
	}
	hourlyDays := cfg.HourlySummaryRetentionDays
	if hourlyDays < 0 || hourlyDays > 3650 {
		hourlyDays = DefaultRuntimeSettings().HourlySummaryRetentionDays
	}
	summaryDays := cfg.SummaryDataRetentionDays
	if summaryDays < 0 || summaryDays > 3650 {
		summaryDays = 0
	}
	if summaryDays > 0 && summaryDays < detailDays {
		summaryDays = detailDays
	}

	detailCutoff := nowUTC.AddDate(0, 0, -detailDays)
	dimCutoff := nowUTC.AddDate(0, 0, -dimDays)
	sessionSaltCutoff := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -2, 0)

	var hourlyCutoff *time.Time
	if hourlyDays > 0 {
		t := nowUTC.AddDate(0, 0, -hourlyDays)
		hourlyCutoff = &t
	}
	var summaryLocalDayCutoff *time.Time
	if summaryDays > 0 {
		sumTs := nowUTC.AddDate(0, 0, -summaryDays)
		safeDay := time.Date(sumTs.Year(), sumTs.Month(), sumTs.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		summaryLocalDayCutoff = &safeDay
	}

	return RetentionPolicy{
		Now:                   nowUTC,
		DetailRetentionDays:   detailDays,
		DimRetentionDays:      dimDays,
		HourlyRetentionDays:   hourlyDays,
		SummaryRetentionDays:  summaryDays,
		DetailCutoff:          detailCutoff,
		DimCutoff:             dimCutoff,
		SessionSaltCutoff:     sessionSaltCutoff,
		HourlyCutoff:          hourlyCutoff,
		SummaryLocalDayCutoff: summaryLocalDayCutoff,
	}
}

// RetentionGCPreview 表示只读 Dry-Run 预估结果，供管理员在清理前确认影响范围与安全水位。
type RetentionGCPreview struct {
	DetailRetentionDays     int        `json:"detail_retention_days"`
	DimRetentionDays        int        `json:"dim_retention_days"`
	HourlyRetentionDays     int        `json:"hourly_summary_retention_days"`
	SummaryRetentionDays    int        `json:"summary_data_retention_days"`
	DetailCutoff            time.Time  `json:"detail_cutoff"`
	EffectiveDetailCutoff   time.Time  `json:"effective_detail_cutoff"`
	DimCutoff               time.Time  `json:"dim_cutoff"`
	HourlyCutoff            *time.Time `json:"hourly_cutoff,omitempty"`
	SummaryLocalDayCutoff   *time.Time `json:"summary_local_day_cutoff,omitempty"`
	UnprocessedWatermarkCap bool       `json:"unprocessed_watermark_cap"`
	BackfillWatermarkCap    bool       `json:"backfill_watermark_cap"`
	EventsToDelete          int64      `json:"events_to_delete"`
	SessionSeqToDelete      int64      `json:"session_seq_to_delete"`
	DimRowsToDelete         int64      `json:"dim_rows_to_delete"`
	VisitRowsToDelete       int64      `json:"visit_rows_to_delete"`
	HourlyRowsToDelete      int64      `json:"hourly_rows_to_delete"`
	DailyRowsToFold         int64      `json:"daily_rows_to_fold"`
	DailyRowsPreserved      int64      `json:"daily_rows_preserved"`
	ArchiveSitesCount       int64      `json:"archive_sites_count"`
	TelemetryToDelete       int64      `json:"telemetry_to_delete"`
	VitalsToDelete          int64      `json:"vitals_to_delete"`
	AuthSessionsToDelete    int64      `json:"auth_sessions_to_delete,omitempty"`
	AuthAuditsToDelete      int64      `json:"auth_audits_to_delete,omitempty"`
	LinkHitsToDelete        int64      `json:"link_hits_to_delete,omitempty"`
	StepUpTicketsToDelete   int64      `json:"step_up_tickets_to_delete,omitempty"`
}

// RetentionGCReport 记录单次分层数据保留清理的各域执行数量，供结构化日志、管理接口与黄金测试断言。
type RetentionGCReport struct {
	Cutoff                  time.Time `json:"cutoff"`
	EffectiveDetailCutoff   time.Time `json:"effective_detail_cutoff"`
	UnprocessedWatermarkCap bool      `json:"unprocessed_watermark_cap"`
	BackfillWatermarkCap    bool      `json:"backfill_watermark_cap"`
	BackfilledDailyRows     int64     `json:"backfilled_daily_rows"`
	EventsDeleted           int64     `json:"events_deleted"`
	WatermarksDeleted       int64     `json:"watermarks_deleted"`
	SessionSeqDeleted       int64     `json:"session_seq_deleted"`
	DimRowsDeleted          int64     `json:"dim_rows_deleted"`
	VisitRowsDeleted        int64     `json:"visit_rows_deleted"`
	HourlyRowsDeleted       int64     `json:"hourly_rows_deleted"`
	DailyRowsFolded         int64     `json:"daily_rows_folded"`
	RollupsDeleted          int64     `json:"rollups_deleted"`
	TelemetryRows           int64     `json:"telemetry_rows"`
	VitalsRows              int64     `json:"vitals_rows"`
	AuthSessionsDeleted     int64     `json:"auth_sessions_deleted,omitempty"`
	AuthAuditsDeleted       int64     `json:"auth_audits_deleted,omitempty"`
	LinkHitsDeleted         int64     `json:"link_hits_deleted,omitempty"`
	StepUpTicketsDeleted    int64     `json:"step_up_tickets_deleted,omitempty"`
	LockSkipped             bool      `json:"lock_skipped,omitempty"`
	HasMore                 bool      `json:"has_more"`
}

// RetentionPurger 是 platform.settings 声明的数据保留期分层清理与 Dry-Run 预览跨域窄口（通则 §1.8）。
// 实现由组合根按批次开启独立短事务执行，杜绝长事务锁表与未汇总误删。
type RetentionPurger interface {
	RunRetentionPurge(ctx context.Context, policy RetentionPolicy) (RetentionGCReport, error)
	PreviewRetentionPurge(ctx context.Context, policy RetentionPolicy) (RetentionGCPreview, error)
}
