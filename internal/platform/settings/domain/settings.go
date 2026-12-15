package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	RefreshInterval = 15 * time.Second

	KeyAllowPublicRegistration   = "allow_public_registration"
	KeyDefaultDataRetentionDays  = "default_data_retention_days"
	KeyMaxEventsPerMinutePerSite = "max_events_per_minute_per_site"
	KeyReplaySampleRate          = "replay_sample_rate"
	KeyAllowedWebhookDomains     = "allowed_webhook_domains"
	KeyRequireStepUpAdminWrites  = "require_step_up_for_admin_writes"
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
	AllowPublicRegistration      bool      `json:"allow_public_registration"`
	DefaultDataRetentionDays     int       `json:"default_data_retention_days"`
	MaxEventsPerMinutePerSite    int       `json:"max_events_per_minute_per_site"`
	ReplaySampleRate             float64   `json:"replay_sample_rate"`
	AllowedWebhookDomains        []string  `json:"allowed_webhook_domains"`
	RequireStepUpForAdminWrites  bool      `json:"require_step_up_for_admin_writes"`
	UpdatedAt                    time.Time `json:"updated_at"`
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
		ReplaySampleRate:            0.15,
		AllowedWebhookDomains:       []string{},
		RequireStepUpForAdminWrites: false,
	}
}

// ValidateRuntimeSettings 强校运营配置合法区间与 Webhook 域名防 SSRF 白名单。
func ValidateRuntimeSettings(in RuntimeSettings) (RuntimeSettings, error) {
	if in.DefaultDataRetentionDays < 7 || in.DefaultDataRetentionDays > 3650 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if in.MaxEventsPerMinutePerSite < 100 || in.MaxEventsPerMinutePerSite > 5_000_000 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if in.ReplaySampleRate < 0 || in.ReplaySampleRate > 1 {
		return RuntimeSettings{}, ErrInvalidSettingValue
	}
	if len(in.AllowedWebhookDomains) > 32 {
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
		case KeyReplaySampleRate:
			var v float64
			if json.Unmarshal(r.ValueJSON, &v) == nil {
				cfg.ReplaySampleRate = v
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
		{KeyReplaySampleRate, "会话录屏默认采样率（0.0..1.0）", cfg.ReplaySampleRate},
		{KeyAllowedWebhookDomains, "允许外发 Webhook 的公网域名白名单", cfg.AllowedWebhookDomains},
		{KeyRequireStepUpAdminWrites, "已启用 2FA 的管理员修改平台配置时是否强制二次确认票", cfg.RequireStepUpForAdminWrites},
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
	Cutoff          time.Time
	EventsDeleted   int64
	RollupsDeleted  int64
	RecordingsRows  int64
	TelemetryRows   int64
	VitalsRows      int64
	BlobsDeleted    int
	BlobDeleteError int
}

// RetentionPurger 是 platform.settings 声明的数据保留期清理跨域窄口（通则 §1.8）。
// 实现由组合根按座开启独立短事务清理过期行，并在事务提交后于事务外删除失联 .pack 与热图快照大对象。
type RetentionPurger interface {
	RunRetentionPurge(ctx context.Context, cutoff time.Time) (RetentionGCReport, error)
}
