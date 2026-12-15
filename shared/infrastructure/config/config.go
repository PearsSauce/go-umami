package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Source 定义运营可动态刷新配置的读取口（通则 §10.2）。
// 业务代码只能通过调用该函数获取当前值，禁止将返回值缓存在结构体字段中。
type Source[T any] func() T

// EnvConfig 仅存放需要重启生效的部署期只读配置（规范 §11.1）。
type EnvConfig struct {
	ListenAddr            string
	DatabaseURL           string
	DatabaseReplicaURL    string
	RedisURL              string
	RedisKeyPrefix        string
	BlobStoreDir          string
	IngestWALPath         string
	IngestSalt            string
	FieldEncryptionKey    string
	ReplaySandboxOrigin   string
	CORSAllowedOrigins    []string
	IPLocationURL         string
	IPLocationTimeout     time.Duration
	UmamiCompatAPIEnabled bool
}

// LoadEnv 从环境变量加载部署期配置。
func LoadEnv() EnvConfig {
	listen := os.Getenv("LISTEN_ADDR")
	if listen == "" {
		listen = ":8080"
	}
	blobDir := os.Getenv("BLOB_STORE_DIR")
	if blobDir == "" {
		blobDir = "./data/blobs"
	}
	walPath := os.Getenv("INGEST_WAL_PATH")
	if walPath == "" {
		walPath = "./data/lane1.wal"
	}
	ingestSalt := os.Getenv("INGEST_SALT")
	if ingestSalt == "" {
		ingestSalt = "umami-dev-salt"
	}
	fieldKey := os.Getenv("FIELD_ENCRYPTION_KEY")
	if fieldKey == "" {
		fieldKey = "umami-dev-field-encryption-key-change-in-prod"
	}
	var origins []string
	if raw := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); raw != "" {
		for _, item := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
	}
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
	compatAPIEnabled := true
	if rawCompat, exists := os.LookupEnv("UMAMI_COMPAT_API_ENABLED"); exists {
		v := strings.ToLower(strings.TrimSpace(rawCompat))
		if v == "false" || v == "0" || v == "off" || v == "disabled" {
			compatAPIEnabled = false
		}
	}
	redisKeyPrefix := strings.TrimSpace(os.Getenv("REDIS_KEY_PREFIX"))
	if redisKeyPrefix == "" {
		redisKeyPrefix = "umami"
	}
	return EnvConfig{
		ListenAddr:            listen,
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		DatabaseReplicaURL:    os.Getenv("DATABASE_REPLICA_URL"),
		RedisURL:              strings.TrimSpace(os.Getenv("REDIS_URL")),
		RedisKeyPrefix:        redisKeyPrefix,
		BlobStoreDir:          blobDir,
		IngestWALPath:         walPath,
		IngestSalt:            ingestSalt,
		FieldEncryptionKey:    fieldKey,
		ReplaySandboxOrigin:   os.Getenv("REPLAY_SANDBOX_ORIGIN"),
		CORSAllowedOrigins:    origins,
		IPLocationURL:         ipLocationURL,
		IPLocationTimeout:     ipLocationTimeout,
		UmamiCompatAPIEnabled: compatAPIEnabled,
	}
}
