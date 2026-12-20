package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	authndomain "umami-go/internal/iam/authn/domain"
)

const (
	positiveKeyCacheTTL   = 60 * time.Second
	negativeKeyCacheTTL   = 30 * time.Second
	es256CoordBytes       = 32
	maxPubKeyCacheEntries = 2048
)

// PublicKeyResolver 按 kid 拉取验签公钥；允许挂接配置源或数据库密钥表。
type PublicKeyResolver func(kid string) (*ecdsa.PublicKey, bool)

type cachedPubKey struct {
	key       *ecdsa.PublicKey
	found     bool
	expiresAt time.Time
}

// ES256Signer 实现非对称 ES256 + kid 轮换签名与验签器（规范 §9.1）。
// 公钥按 kid 正缓存 60s、负缓存 30s，兼顾新密钥即时可见与随机 kid 防穿透。
type ES256Signer struct {
	mu          sync.RWMutex
	activeKID   string
	activeKey   *ecdsa.PrivateKey
	resolver    PublicKeyResolver
	pubKeyCache map[string]cachedPubKey
	nowFn       func() time.Time
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	KID string `json:"kid"`
}

// NewES256Signer 使用指定活跃私钥与可选外部公钥解析器构造 ES256 签名器。
func NewES256Signer(activeKID string, activeKey *ecdsa.PrivateKey, resolver PublicKeyResolver) (*ES256Signer, error) {
	if strings.TrimSpace(activeKID) == "" || activeKey == nil {
		return nil, errors.New("es256: active kid and private key are required")
	}
	if activeKey.Curve != elliptic.P256() {
		return nil, errors.New("es256: private key must use P-256 curve")
	}
	s := &ES256Signer{
		activeKID:   activeKID,
		activeKey:   activeKey,
		resolver:    resolver,
		pubKeyCache: make(map[string]cachedPubKey),
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
	return s, nil
}

// NewDeferredES256Signer 构造延迟装载活跃私钥的 ES256 签名器，供组合根在数据库迁移完成后装载持久化密钥。
// 在 ActivateKey 完成前调用 SignAccessToken 会明确返回 ErrSigningKeyNotReady，防止静默退化为随机临时密钥。
func NewDeferredES256Signer(resolver PublicKeyResolver) *ES256Signer {
	return &ES256Signer{
		resolver:    resolver,
		pubKeyCache: make(map[string]cachedPubKey),
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

// NewEphemeralES256Signer 生成开发与本地测试用临时 P-256 密钥对。
func NewEphemeralES256Signer(kid string) (*ES256Signer, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate P-256 key: %w", err)
	}
	return NewES256Signer(kid, priv, nil)
}

// ActivateKey 装载或切换当前活跃签发密钥；若已有旧活跃密钥，同步缓存其公钥以保障切换瞬间旧票平稳验签。
func (s *ES256Signer) ActivateKey(kid string, key *ecdsa.PrivateKey) error {
	if strings.TrimSpace(kid) == "" || key == nil || key.Curve != elliptic.P256() {
		return errors.New("es256: invalid activation key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeKey != nil && s.activeKID != "" && s.activeKID != kid {
		s.pubKeyCache[s.activeKID] = cachedPubKey{
			key:       &s.activeKey.PublicKey,
			found:     true,
			expiresAt: s.nowFn().Add(positiveKeyCacheTTL),
		}
	}
	s.activeKID = kid
	s.activeKey = key
	delete(s.pubKeyCache, kid)
	return nil
}

// ActivateKeyPEM 解析 PKCS#8 P-256 私钥字节并设为当前活跃签发密钥，供应用层用例无加密细节依赖地装配。
func (s *ES256Signer) ActivateKeyPEM(kid string, pkcs8DER []byte) error {
	priv, err := ParseP256PrivateKeyPKCS8(pkcs8DER)
	if err != nil {
		return err
	}
	return s.ActivateKey(kid, priv)
}

// ActiveKID 返回当前活跃签发密钥的 kid，未装载时返回空串。
func (s *ES256Signer) ActiveKID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activeKID
}

// RotateKey 轮换当前活跃签发密钥，同时保留历史公钥供未过期令牌平滑验签。
func (s *ES256Signer) RotateKey(newKID string, newKey *ecdsa.PrivateKey) error {
	if strings.TrimSpace(newKID) == "" || newKey == nil || newKey.Curve != elliptic.P256() {
		return errors.New("es256: invalid rotation key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oldKID := s.activeKID
	oldPub := &s.activeKey.PublicKey
	prevResolver := s.resolver
	s.resolver = func(kid string) (*ecdsa.PublicKey, bool) {
		if kid == oldKID {
			return oldPub, true
		}
		if prevResolver != nil {
			return prevResolver(kid)
		}
		return nil, false
	}
	s.activeKID = newKID
	s.activeKey = newKey
	delete(s.pubKeyCache, newKID)
	return nil
}

func (s *ES256Signer) SignAccessToken(claims authndomain.TokenClaims) (string, error) {
	if strings.TrimSpace(claims.SessionNo) == "" {
		return "", authndomain.ErrMissingSessionID
	}
	s.mu.RLock()
	kid := s.activeKID
	priv := s.activeKey
	s.mu.RUnlock()
	if priv == nil || strings.TrimSpace(kid) == "" {
		return "", authndomain.ErrSigningKeyNotReady
	}

	headerJSON, err := json.Marshal(jwtHeader{Alg: "ES256", Typ: "JWT", KID: kid})
	if err != nil {
		return "", fmt.Errorf("marshal header: %w", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal claims: %w", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))

	r, sv, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		return "", fmt.Errorf("ecdsa sign: %w", err)
	}
	sig := make([]byte, es256CoordBytes*2)
	r.FillBytes(sig[:es256CoordBytes])
	sv.FillBytes(sig[es256CoordBytes:])

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (s *ES256Signer) VerifyAccessToken(raw string, now time.Time) (authndomain.TokenClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	var hdr jwtHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	if hdr.Alg != "ES256" || strings.TrimSpace(hdr.KID) == "" {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}

	pubKey, ok := s.resolvePublicKey(hdr.KID, now)
	if !ok || pubKey == nil {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) != es256CoordBytes*2 {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	r := new(big.Int).SetBytes(sigBytes[:es256CoordBytes])
	sv := new(big.Int).SetBytes(sigBytes[es256CoordBytes:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pubKey, digest[:], r, sv) {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	var claims authndomain.TokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	// 票上没有会话号一律拒绝，防止伪造票绕过会话存活检查（通则 §8.2）。
	if strings.TrimSpace(claims.SessionNo) == "" {
		return authndomain.TokenClaims{}, authndomain.ErrMissingSessionID
	}
	if now.Unix() >= claims.ExpiresAt {
		return authndomain.TokenClaims{}, authndomain.ErrTokenExpired
	}
	claims.KID = hdr.KID
	return claims, nil
}

func (s *ES256Signer) resolvePublicKey(kid string, now time.Time) (*ecdsa.PublicKey, bool) {
	s.mu.RLock()
	if s.activeKey != nil && kid == s.activeKID {
		pub := &s.activeKey.PublicKey
		s.mu.RUnlock()
		return pub, true
	}
	if entry, ok := s.pubKeyCache[kid]; ok && now.Before(entry.expiresAt) {
		s.mu.RUnlock()
		return entry.key, entry.found
	}
	resolver := s.resolver
	s.mu.RUnlock()

	var pub *ecdsa.PublicKey
	var found bool
	if resolver != nil {
		pub, found = resolver(kid)
	}

	ttl := negativeKeyCacheTTL
	if found && pub != nil {
		ttl = positiveKeyCacheTTL
	}
	s.mu.Lock()
	if len(s.pubKeyCache) >= maxPubKeyCacheEntries {
		for k, entry := range s.pubKeyCache {
			if !now.Before(entry.expiresAt) {
				delete(s.pubKeyCache, k)
			}
		}
		if len(s.pubKeyCache) >= maxPubKeyCacheEntries {
			s.pubKeyCache = make(map[string]cachedPubKey)
		}
	}
	s.pubKeyCache[kid] = cachedPubKey{
		key:       pub,
		found:     found && pub != nil,
		expiresAt: now.Add(ttl),
	}
	s.mu.Unlock()
	return pub, found && pub != nil
}

func (s *ES256Signer) GenerateRefreshToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	plain := base64.RawURLEncoding.EncodeToString(raw)
	return plain, s.HashRefreshToken(plain), nil
}

func (s *ES256Signer) HashRefreshToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
