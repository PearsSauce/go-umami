package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// KeyPrefixMarker 统一标识开放生态 Bearer API Key，供鉴权中间件与 ES256 JWT 无歧义分流。
	KeyPrefixMarker = "umk_"
	maxExpiryDays   = 365
)

var allowedScopes = map[string]bool{
	"analytics:read": true,
	"websites:read":  true,
	"websites:write": true,
	"teams:read":     true,
}

var (
	ErrKeyNotFound     = errors.New("apikey: not found")
	ErrKeyInvalid      = errors.New("apikey: invalid or revoked")
	ErrInvalidKeyName  = errors.New("apikey: invalid name")
	ErrInvalidScopes   = errors.New("apikey: invalid or empty scopes")
	ErrInvalidExpiry   = errors.New("apikey: expiry must be between now and 365 days")
	ErrAPIKeyForbidden = errors.New("apikey: api key sessions cannot manage api keys")
)

// APIKey 为开放生态访问密钥聚合根；KeyHash 严禁向任何 JSON 响应序列化。
type APIKey struct {
	ID        uuid.UUID  `json:"id"`
	UserID    uuid.UUID  `json:"user_id"`
	Name      string     `json:"name"`
	KeyPrefix string     `json:"key_prefix"`
	KeyHash   string     `json:"-"`
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// IssuedAPIKey 仅在签发当次向调用方返回明文 RawKey，落库只保留 SHA-256 摘要（规范 §9.1）。
type IssuedAPIKey struct {
	Key    APIKey `json:"key"`
	RawKey string `json:"raw_key"`
}

// VerifiedKeyPrincipal 表示通过 API Key 实时核验后的调用主体与授权作用域。
type VerifiedKeyPrincipal struct {
	KeyID  uuid.UUID
	UserID uuid.UUID
	Role   string
	Scopes []string
}

// ValidateNewKey 校验密钥名称、白名单作用域并去重，同时校验可选过期时间上界。
func ValidateNewKey(name string, scopes []string, expiresAt *time.Time, now time.Time) (string, []string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", nil, ErrInvalidKeyName
	}
	if len(scopes) == 0 {
		scopes = []string{"analytics:read", "websites:read"}
	}
	seen := make(map[string]bool, len(scopes))
	cleanScopes := make([]string, 0, len(scopes))
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if !allowedScopes[s] {
			return "", nil, fmt.Errorf("%w: %s", ErrInvalidScopes, s)
		}
		if !seen[s] {
			seen[s] = true
			cleanScopes = append(cleanScopes, s)
		}
	}
	if expiresAt != nil {
		exp := expiresAt.UTC()
		if !exp.After(now.UTC()) || exp.After(now.UTC().Add(maxExpiryDays*24*time.Hour)) {
			return "", nil, ErrInvalidExpiry
		}
	}
	return name, cleanScopes, nil
}

// GenerateKey 生成 192 bit 随机熵开放 API Key（格式 umk_<8hex>_<48hex>）及其展示前缀与 SHA-256 摘要。
func GenerateKey() (keyPrefix, rawKey, keyHash string, err error) {
	prefixBytes := make([]byte, 4)
	secretBytes := make([]byte, 24)
	if _, err := rand.Read(prefixBytes); err != nil {
		return "", "", "", fmt.Errorf("generate api key prefix: %w", err)
	}
	if _, err := rand.Read(secretBytes); err != nil {
		return "", "", "", fmt.Errorf("generate api key secret: %w", err)
	}
	keyPrefix = KeyPrefixMarker + hex.EncodeToString(prefixBytes)
	rawKey = keyPrefix + "_" + hex.EncodeToString(secretBytes)
	keyHash = HashKey(rawKey)
	return keyPrefix, rawKey, keyHash, nil
}

// HashKey 计算完整 API Key 的 SHA-256 十六进制摘要。
func HashKey(rawKey string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawKey)))
	return hex.EncodeToString(sum[:])
}
