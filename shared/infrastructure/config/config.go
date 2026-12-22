package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	EnvProd = "prod"
	EnvDev  = "dev"

	defaultDevIngestSalt         = "umami-dev-salt"
	defaultDevFieldEncryptionKey = "umami-dev-field-encryption-key-change-in-prod"
)

// Source 定义运营可动态刷新配置的读取口（通则 §10.2）。
// 业务代码只能通过调用该函数获取当前值，禁止将返回值缓存在结构体字段中。
type Source[T any] func() T

// EnvConfig 仅存放需要重启生效的部署期只读配置（规范 §11.1）。
type EnvConfig struct {
	AppEnv                  string
	ListenAddr              string
	DatabaseURL             string
	DatabaseReplicaURL      string
	DBMaxConns              int32
	DBMinConns              int32
	DBReplicaMaxConns       int32
	DBConnMaxLifetime       time.Duration
	DBConnMaxIdleTime       time.Duration
	DBHealthCheckPeriod     time.Duration
	HTTPReadHeaderTimeout   time.Duration
	HTTPReadTimeout         time.Duration
	HTTPWriteTimeout        time.Duration
	HTTPIdleTimeout         time.Duration
	RedisURL                string
	RedisKeyPrefix          string
	IngestWALPath           string
	IngestWALSyncOnAppend   bool
	MetricsBearerToken      string
	SpoolDir                string
	VitalsSpoolCapacity     int
	TelemetrySpoolCapacity  int
	LinkHitsSpoolCapacity   int
	IngestSalt              string
	FieldEncryptionKey      string
	CORSAllowedOrigins      []string
	TrustedProxyCIDRs       []string
	TrustedProxyDisabled    bool
	TrustedClientIPHeaders  []string
	IPLocationURL           string
	IPLocationTimeout       time.Duration
	UmamiCompatAPIEnabled   bool
	MCPEnabled              bool
	MCPRateLimitPerMin      int
	BootstrapAdminEmail     string
	TqqSSOEnabled           bool
	TqqSSODisplayName       string
	TqqSSOIssuer            string
	TqqSSOClientID          string
	TqqSSOClientSecret      string
	TqqSSORedirectURI       string
	TqqSSOScopes            []string
	TqqSSOLocalLoginEnabled bool
	TqqSSOAutoProvision     bool
	TqqSSOAdminEmails       []string
	TqqSSOAdminSubjects     []string
}

// IsDev 判定当前是否显式运行在本地开发模式（仅 APP_ENV=dev/development/local 返回 true）。
func (c EnvConfig) IsDev() bool {
	return normalizeAppEnv(c.AppEnv) == EnvDev
}

// IsProd 判定当前是否运行在生产安全模式（默认行为，禁用任何演示账号与开发兜底）。
func (c EnvConfig) IsProd() bool {
	return !c.IsDev()
}

// ValidateProductionSafety 在生产模式下强校验核心密钥已替换为非默认高熵值，防止带病启动。
func (c EnvConfig) ValidateProductionSafety() error {
	if c.IsDev() {
		return nil
	}
	salt := strings.TrimSpace(c.IngestSalt)
	if salt == "" || salt == defaultDevIngestSalt || strings.HasPrefix(salt, "replace-with-") || strings.HasPrefix(salt, "replace_with_") {
		return errors.New("config: INGEST_SALT must be explicitly configured with a high-entropy secret in prod mode (or set APP_ENV=dev for local development)")
	}
	key := strings.TrimSpace(c.FieldEncryptionKey)
	if key == "" || key == defaultDevFieldEncryptionKey || strings.HasPrefix(key, "replace-with-") || strings.HasPrefix(key, "replace_with_") {
		return errors.New("config: FIELD_ENCRYPTION_KEY must be explicitly configured with a high-entropy secret in prod mode (or set APP_ENV=dev for local development)")
	}
	if len(key) < 16 {
		return fmt.Errorf("config: FIELD_ENCRYPTION_KEY length (%d) must be at least 16 characters in prod mode", len(key))
	}
	return nil
}

func normalizeAppEnv(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "dev", "development", "local":
		return EnvDev
	default:
		return EnvProd
	}
}

// EffectiveLocalLoginEnabled 返回当前生效的本地账号口令登录开关。
// 当外部 SSO 未启用时恒为 true，防止配置误关本地登录导致整站锁死。
func (c EnvConfig) EffectiveLocalLoginEnabled() bool {
	if !c.TqqSSOEnabled {
		return true
	}
	return c.TqqSSOLocalLoginEnabled
}

func parseEnvBool(key string, defaultVal bool) (bool, bool) {
	raw, exists := os.LookupEnv(key)
	if !exists {
		return defaultVal, false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on", "enabled":
		return true, true
	case "false", "0", "no", "off", "disabled":
		return false, true
	default:
		return defaultVal, true
	}
}

func parseCSVUnique(raw string, toLower bool) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';'
	}) {
		v := strings.TrimSpace(part)
		if toLower {
			v = strings.ToLower(v)
		}
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func parseOIDCScopes(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{"openid", "profile", "email", "offline_access"}
	}
	seen := make(map[string]struct{})
	var scopes []string
	hasOpenID := false
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t'
	}) {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if v == "openid" {
			hasOpenID = true
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		scopes = append(scopes, v)
	}
	if !hasOpenID {
		scopes = append([]string{"openid"}, scopes...)
	}
	return scopes
}

// LoadEnv 从环境变量加载部署期配置；APP_ENV 默认为 prod，防止生产漏配暴露开发态能力。
func LoadEnv() EnvConfig {
	appEnv := normalizeAppEnv(os.Getenv("APP_ENV"))
	listen := os.Getenv("LISTEN_ADDR")
	if listen == "" {
		listen = ":8080"
	}
	walPath := os.Getenv("INGEST_WAL_PATH")
	if walPath == "" {
		walPath = "./data/lane1.wal"
	}
	walSync, _ := parseEnvBool("INGEST_WAL_SYNC_ON_APPEND", false)
	ingestSalt := strings.TrimSpace(os.Getenv("INGEST_SALT"))
	if ingestSalt == "" && appEnv == EnvDev {
		ingestSalt = defaultDevIngestSalt
	}
	fieldKey := strings.TrimSpace(os.Getenv("FIELD_ENCRYPTION_KEY"))
	if fieldKey == "" && appEnv == EnvDev {
		fieldKey = defaultDevFieldEncryptionKey
	}
	var origins []string
	if raw := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); raw != "" {
		for _, item := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
	}
	trustedProxyCIDRs := DefaultTrustedProxyCIDRs()
	trustedProxyDisabled := false
	if rawCIDRs, exists := os.LookupEnv("TRUSTED_PROXY_CIDRS"); exists {
		trimmed := strings.TrimSpace(rawCIDRs)
		switch strings.ToLower(trimmed) {
		case "none", "off", "disabled":
			trustedProxyCIDRs = nil
			trustedProxyDisabled = true
		case "":
			// 留空保持默认环回与内网/Docker 网桥可信代理集合。
		default:
			trustedProxyCIDRs = parseCSVUnique(trimmed, false)
		}
	}
	trustedClientIPHeaders := parseCSVUnique(os.Getenv("TRUSTED_CLIENT_IP_HEADER"), false)
	ipLocationURL := strings.TrimSpace(os.Getenv("IP_LOCATION_URL"))
	if _, exists := os.LookupEnv("IP_LOCATION_URL"); !exists {
		ipLocationURL = "https://v1.tqq.me/v1/ipLocation"
	} else if strings.EqualFold(ipLocationURL, "off") || strings.EqualFold(ipLocationURL, "disabled") {
		ipLocationURL = ""
	}
	ipLocationTimeout := 1200 * time.Millisecond
	if rawMS := strings.TrimSpace(os.Getenv("IP_LOCATION_TIMEOUT_MS")); rawMS != "" {
		if ms, err := strconv.Atoi(rawMS); err == nil && ms >= 100 && ms <= 10000 {
			ipLocationTimeout = time.Duration(ms) * time.Millisecond
		}
	}
	compatAPIEnabled, _ := parseEnvBool("UMAMI_COMPAT_API_ENABLED", true)
	mcpEnabled, _ := parseEnvBool("MCP_ENABLED", true)
	mcpRateLimitPerMin := 60
	if rawRL := strings.TrimSpace(os.Getenv("MCP_RATE_LIMIT_PER_MIN")); rawRL != "" {
		if v, err := strconv.Atoi(rawRL); err == nil && v >= 10 && v <= 600 {
			mcpRateLimitPerMin = v
		}
	}
	redisKeyPrefix := strings.TrimSpace(os.Getenv("REDIS_KEY_PREFIX"))
	if redisKeyPrefix == "" {
		redisKeyPrefix = "umami"
	}
	ssoClientID := strings.TrimSpace(os.Getenv("TQQ_SSO_CLIENT_ID"))
	ssoEnabled, ssoExplicit := parseEnvBool("TQQ_SSO_ENABLED", false)
	if !ssoExplicit && ssoClientID != "" {
		ssoEnabled = true
	}
	ssoIssuer := strings.TrimRight(strings.TrimSpace(os.Getenv("TQQ_SSO_ISSUER")), "/")
	if ssoIssuer == "" {
		ssoIssuer = "https://accounts.tqq.me"
	}
	ssoDisplayName := strings.TrimSpace(os.Getenv("TQQ_SSO_DISPLAY_NAME"))
	if ssoDisplayName == "" {
		ssoDisplayName = "青桔通行证"
	}
	ssoLocalLogin, _ := parseEnvBool("TQQ_SSO_LOCAL_LOGIN_ENABLED", true)
	ssoAutoProvision, _ := parseEnvBool("TQQ_SSO_AUTO_PROVISION", true)
	dbMaxConns := parseEnvInt32("DB_MAX_CONNS", 25, 2, 500)
	dbMinConns := parseEnvInt32("DB_MIN_CONNS", 2, 0, dbMaxConns)
	dbReplicaMaxConns := parseEnvInt32("DB_REPLICA_MAX_CONNS", 15, 2, 500)
	return EnvConfig{
		AppEnv:                  appEnv,
		ListenAddr:              listen,
		DatabaseURL:             os.Getenv("DATABASE_URL"),
		DatabaseReplicaURL:      os.Getenv("DATABASE_REPLICA_URL"),
		DBMaxConns:              dbMaxConns,
		DBMinConns:              dbMinConns,
		DBReplicaMaxConns:       dbReplicaMaxConns,
		DBConnMaxLifetime:       parseEnvDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute, time.Minute, 24*time.Hour),
		DBConnMaxIdleTime:       parseEnvDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute, 30*time.Second, 2*time.Hour),
		DBHealthCheckPeriod:     parseEnvDuration("DB_HEALTH_CHECK_PERIOD", 30*time.Second, 5*time.Second, 10*time.Minute),
		HTTPReadHeaderTimeout:   parseEnvDuration("HTTP_READ_HEADER_TIMEOUT", 10*time.Second, time.Second, time.Minute),
		HTTPReadTimeout:         parseEnvDuration("HTTP_READ_TIMEOUT", 30*time.Second, 5*time.Second, 5*time.Minute),
		HTTPWriteTimeout:        parseEnvDuration("HTTP_WRITE_TIMEOUT", 60*time.Second, 5*time.Second, 10*time.Minute),
		HTTPIdleTimeout:         parseEnvDuration("HTTP_IDLE_TIMEOUT", 120*time.Second, 10*time.Second, 30*time.Minute),
		RedisURL:                strings.TrimSpace(os.Getenv("REDIS_URL")),
		RedisKeyPrefix:          redisKeyPrefix,
		IngestWALPath:           walPath,
		IngestWALSyncOnAppend:   walSync,
		MetricsBearerToken:      strings.TrimSpace(os.Getenv("METRICS_BEARER_TOKEN")),
		SpoolDir:                strings.TrimSpace(os.Getenv("SPOOL_DIR")),
		VitalsSpoolCapacity:     int(parseEnvInt32("VITALS_SPOOL_CAPACITY", 4096, 1, 65536)),
		TelemetrySpoolCapacity:  int(parseEnvInt32("TELEMETRY_SPOOL_CAPACITY", 4096, 1, 65536)),
		LinkHitsSpoolCapacity:   int(parseEnvInt32("LINK_HITS_SPOOL_CAPACITY", 4096, 1, 65536)),
		IngestSalt:              ingestSalt,
		FieldEncryptionKey:      fieldKey,
		CORSAllowedOrigins:      origins,
		TrustedProxyCIDRs:       trustedProxyCIDRs,
		TrustedProxyDisabled:    trustedProxyDisabled,
		TrustedClientIPHeaders:  trustedClientIPHeaders,
		IPLocationURL:           ipLocationURL,
		IPLocationTimeout:       ipLocationTimeout,
		UmamiCompatAPIEnabled:   compatAPIEnabled,
		MCPEnabled:              mcpEnabled,
		MCPRateLimitPerMin:      mcpRateLimitPerMin,
		BootstrapAdminEmail:     strings.ToLower(strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_EMAIL"))),
		TqqSSOEnabled:           ssoEnabled,
		TqqSSODisplayName:       ssoDisplayName,
		TqqSSOIssuer:            ssoIssuer,
		TqqSSOClientID:          ssoClientID,
		TqqSSOClientSecret:      strings.TrimSpace(os.Getenv("TQQ_SSO_CLIENT_SECRET")),
		TqqSSORedirectURI:       strings.TrimSpace(os.Getenv("TQQ_SSO_REDIRECT_URI")),
		TqqSSOScopes:            parseOIDCScopes(os.Getenv("TQQ_SSO_SCOPES")),
		TqqSSOLocalLoginEnabled: ssoLocalLogin,
		TqqSSOAutoProvision:     ssoAutoProvision,
		TqqSSOAdminEmails:       parseCSVUnique(os.Getenv("TQQ_SSO_ADMIN_EMAILS"), true),
		TqqSSOAdminSubjects:     parseCSVUnique(os.Getenv("TQQ_SSO_ADMIN_SUBJECTS"), false),
	}
}

// DefaultTrustedProxyCIDRs 返回环回、RFC1918 私有网段（含 Docker 网桥）与 IPv6 ULA 默认可信代理范围。
func DefaultTrustedProxyCIDRs() []string {
	return []string{
		"127.0.0.0/8",
		"::1/128",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"fc00::/7",
	}
}

func parseEnvInt32(key string, defaultVal, minVal, maxVal int32) int32 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultVal
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return defaultVal
	}
	v := int32(n)
	if v < minVal || v > maxVal {
		return defaultVal
	}
	return v
}

func parseEnvDuration(key string, defaultVal, minVal, maxVal time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultVal
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < minVal || d > maxVal {
		return defaultVal
	}
	return d
}
