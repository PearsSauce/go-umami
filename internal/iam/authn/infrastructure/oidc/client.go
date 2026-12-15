package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultHTTPTimeout    = 5 * time.Second
	maxResponseBodyBytes  = 64 * 1024
	discoveryCacheTTL     = 30 * time.Minute
	jwksCacheTTL          = 15 * time.Minute
	jwksForceCooldown     = 15 * time.Second
	jwtClockSkewTolerance = 30 * time.Second
	backchannelEventURI   = "http://schemas.openid.net/event/backchannel-logout"
)

var (
	ErrDisabled           = errors.New("oidc: provider disabled")
	ErrInvalidDiscovery   = errors.New("oidc: invalid discovery document")
	ErrInvalidTokenFormat = errors.New("oidc: invalid jwt format")
	ErrUnsupportedAlg     = errors.New("oidc: unsupported jwt alg")
	ErrUnknownKeyID       = errors.New("oidc: unknown jwks kid")
	ErrInvalidSignature   = errors.New("oidc: invalid jwt signature")
	ErrInvalidClaims      = errors.New("oidc: invalid jwt claims")
	ErrLogoutTokenInvalid = errors.New("oidc: invalid backchannel logout token")
	ErrTokenExchange      = errors.New("oidc: authorization code exchange failed")
	ErrTokenRevoke        = errors.New("oidc: upstream token revoke failed")
)

// Config 定义外部 OIDC 提供方（TqqSSO）客户端配置。
// ClientSecret 为空时自动按 public 客户端（client_id + PKCE S256）工作；非空时自动采用 client_secret_basic。
type Config struct {
	Enabled      bool
	DisplayName  string
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Scopes       []string
	HTTPClient   *http.Client
	Now          func() time.Time
}

// DiscoveryDocument 描述 /.well-known/openid-configuration 元数据子集。
type DiscoveryDocument struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
}

// TokenResponse 表示上游 /token 端点返回的裸 JSON 令牌体。
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// IDTokenClaims 为通过 ES256 验签与全套声明校验后的上游 ID Token 载荷。
type IDTokenClaims struct {
	Issuer            string
	Subject           string
	Audience          []string
	Nonce             string
	SID               string
	TokenType         string
	Email             string
	EmailVerified     bool
	Name              string
	PreferredUsername string
	Picture           string
	ExpiresAt         time.Time
}

// LogoutTokenClaims 为通过 OIDC Back-Channel Logout 1.0 六项强校验后的载荷。
type LogoutTokenClaims struct {
	Issuer    string
	Subject   string
	SID       string
	JTI       string
	Audience  []string
	ExpiresAt time.Time
}

// UserInfoProfile 表示从上游 userinfo_endpoint 拉取的实时标准资料声明。
type UserInfoProfile struct {
	Subject           string `json:"sub"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
	Picture           string `json:"picture"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
}

// Client 为零第三方依赖的标准 OIDC 客户端（支持 Discovery、JWKS ES256 验签与冷却刷新、PKCE S256、Back-Channel Logout）。
type Client struct {
	cfg        Config
	httpClient *http.Client
	nowFn      func() time.Time

	mu                sync.RWMutex
	discovery         *DiscoveryDocument
	discoveryExpireAt time.Time
	jwksKeys          map[string]*ecdsa.PublicKey
	jwksExpireAt      time.Time
	lastJWKSForceAt   time.Time
}

// NewClient 构造 OIDC 客户端；当 Enabled 为 true 但缺少 ClientID 或 Issuer 时拒绝启动，避免运行期静默失效。
func NewClient(cfg Config) (*Client, error) {
	cfg.Issuer = strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.ClientSecret = strings.TrimSpace(cfg.ClientSecret)
	cfg.RedirectURI = strings.TrimSpace(cfg.RedirectURI)
	if strings.TrimSpace(cfg.DisplayName) == "" {
		cfg.DisplayName = "青桔通行证"
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "profile", "email", "offline_access"}
	}
	if cfg.Enabled {
		if cfg.Issuer == "" {
			return nil, errors.New("oidc: TQQ_SSO_ISSUER is required when enabled")
		}
		if cfg.ClientID == "" {
			return nil, errors.New("oidc: TQQ_SSO_CLIENT_ID is required when enabled")
		}
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: defaultHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				// 禁止自动跟随重定向，避免上游 3xx 泄露授权凭据或触发 SSRF。
				return http.ErrUseLastResponse
			},
		}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Client{
		cfg:        cfg,
		httpClient: httpClient,
		nowFn:      nowFn,
		jwksKeys:   make(map[string]*ecdsa.PublicKey),
	}, nil
}

func (c *Client) Enabled() bool {
	return c != nil && c.cfg.Enabled
}

func (c *Client) DisplayName() string {
	if c == nil || c.cfg.DisplayName == "" {
		return "青桔通行证"
	}
	return c.cfg.DisplayName
}

func (c *Client) Issuer() string {
	if c == nil {
		return ""
	}
	return c.cfg.Issuer
}

func (c *Client) ClientID() string {
	if c == nil {
		return ""
	}
	return c.cfg.ClientID
}

func (c *Client) ConfiguredRedirectURI() string {
	if c == nil {
		return ""
	}
	return c.cfg.RedirectURI
}

// GenerateRandomURLSafe 生成指定字节数的加密随机 Base64URL 字符串（无填充），用于 state、nonce、PKCE code_verifier 与绑定令牌。
func GenerateRandomURLSafe(numBytes int) (string, error) {
	if numBytes < 16 {
		numBytes = 32
	}
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ComputePKCES256Challenge 计算 RFC 7636 S256 摘要（43 字符 Base64URL 无填充）。
func ComputePKCES256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Discovery 拉取并缓存上游 OIDC 元数据文档，并强制比对 issuer 与配置值完全一致。
func (c *Client) Discovery(ctx context.Context) (DiscoveryDocument, error) {
	if !c.Enabled() {
		return DiscoveryDocument{}, ErrDisabled
	}
	now := c.nowFn()
	c.mu.RLock()
	if c.discovery != nil && now.Before(c.discoveryExpireAt) {
		doc := *c.discovery
		c.mu.RUnlock()
		return doc, nil
	}
	c.mu.RUnlock()

	endpoint := c.cfg.Issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return DiscoveryDocument{}, fmt.Errorf("%w: build request: %w", ErrInvalidDiscovery, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DiscoveryDocument{}, fmt.Errorf("%w: fetch: %w", ErrInvalidDiscovery, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return DiscoveryDocument{}, fmt.Errorf("%w: status %d", ErrInvalidDiscovery, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return DiscoveryDocument{}, fmt.Errorf("%w: read body: %w", ErrInvalidDiscovery, err)
	}
	if len(body) > maxResponseBodyBytes {
		return DiscoveryDocument{}, fmt.Errorf("%w: body too large", ErrInvalidDiscovery)
	}

	var doc DiscoveryDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return DiscoveryDocument{}, fmt.Errorf("%w: decode json: %w", ErrInvalidDiscovery, err)
	}
	doc.Issuer = strings.TrimRight(strings.TrimSpace(doc.Issuer), "/")
	if doc.Issuer != c.cfg.Issuer {
		return DiscoveryDocument{}, fmt.Errorf("%w: issuer mismatch", ErrInvalidDiscovery)
	}
	if strings.TrimSpace(doc.AuthorizationEndpoint) == "" ||
		strings.TrimSpace(doc.TokenEndpoint) == "" ||
		strings.TrimSpace(doc.JWKSURI) == "" {
		return DiscoveryDocument{}, fmt.Errorf("%w: missing required endpoints", ErrInvalidDiscovery)
	}

	c.mu.Lock()
	c.discovery = &doc
	c.discoveryExpireAt = now.Add(discoveryCacheTTL)
	c.mu.Unlock()
	return doc, nil
}

// BuildAuthorizeURL 构造包含强制 PKCE S256、state 与 nonce 的上游授权跳转地址。
func (c *Client) BuildAuthorizeURL(ctx context.Context, redirectURI, state, nonce, codeChallenge string) (string, error) {
	doc, err := c.Discovery(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil {
		return "", fmt.Errorf("parse authorization_endpoint: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", strings.Join(c.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExchangeCode 使用授权码与 PKCE code_verifier 向 /token 端点换取令牌。
// 严格执行公开客户端（表单 client_id）与机密客户端（Authorization: Basic client_secret_basic）的规范分支。
func (c *Client) ExchangeCode(ctx context.Context, code, codeVerifier, redirectURI string) (TokenResponse, error) {
	doc, err := c.Discovery(ctx)
	if err != nil {
		return TokenResponse{}, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", codeVerifier)
	if c.cfg.ClientSecret == "" {
		form.Set("client_id", c.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("%w: build request: %w", ErrTokenExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if c.cfg.ClientSecret != "" {
		req.Header.Set("Authorization", buildClientSecretBasicHeader(c.cfg.ClientID, c.cfg.ClientSecret))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("%w: network error", ErrTokenExchange)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("%w: read body", ErrTokenExchange)
	}
	if len(body) > maxResponseBodyBytes {
		return TokenResponse{}, fmt.Errorf("%w: response too large", ErrTokenExchange)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenResponse{}, fmt.Errorf("%w: upstream status %d", ErrTokenExchange, resp.StatusCode)
	}

	var tok TokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return TokenResponse{}, fmt.Errorf("%w: decode token response", ErrTokenExchange)
	}
	if strings.TrimSpace(tok.IDToken) == "" {
		return TokenResponse{}, fmt.Errorf("%w: missing id_token", ErrTokenExchange)
	}
	return tok, nil
}

// RevokeToken 调用上游 revocation_endpoint 吊销 refresh_token 并附带 revoke_session=true。
func (c *Client) RevokeToken(ctx context.Context, refreshToken string) error {
	if !c.Enabled() || strings.TrimSpace(refreshToken) == "" {
		return nil
	}
	doc, err := c.Discovery(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(doc.RevocationEndpoint) == "" {
		return nil
	}
	form := url.Values{}
	form.Set("token", refreshToken)
	form.Set("token_type_hint", "refresh_token")
	form.Set("revoke_session", "true")
	if c.cfg.ClientSecret == "" {
		form.Set("client_id", c.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.RevocationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%w: build request", ErrTokenRevoke)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if c.cfg.ClientSecret != "" {
		req.Header.Set("Authorization", buildClientSecretBasicHeader(c.cfg.ClientID, c.cfg.ClientSecret))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: network error", ErrTokenRevoke)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: upstream status %d", ErrTokenRevoke, resp.StatusCode)
	}
	return nil
}

// FetchUserInfo 使用上游 access_token 拉取 userinfo_endpoint 实时资料（昵称、头像、邮箱），用于补全 id_token 省略的档案字段。
func (c *Client) FetchUserInfo(ctx context.Context, accessToken string) (UserInfoProfile, error) {
	if !c.Enabled() || strings.TrimSpace(accessToken) == "" {
		return UserInfoProfile{}, nil
	}
	doc, err := c.Discovery(ctx)
	if err != nil {
		return UserInfoProfile{}, err
	}
	if strings.TrimSpace(doc.UserinfoEndpoint) == "" {
		return UserInfoProfile{}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.UserinfoEndpoint, nil)
	if err != nil {
		return UserInfoProfile{}, fmt.Errorf("build userinfo request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(accessToken))
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return UserInfoProfile{}, fmt.Errorf("fetch userinfo: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return UserInfoProfile{}, fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return UserInfoProfile{}, fmt.Errorf("read userinfo body: %w", err)
	}
	if len(body) > maxResponseBodyBytes {
		return UserInfoProfile{}, errors.New("oidc: userinfo body too large")
	}
	var out UserInfoProfile
	if err := json.Unmarshal(body, &out); err != nil {
		return UserInfoProfile{}, fmt.Errorf("decode userinfo: %w", err)
	}
	out.Subject = strings.TrimSpace(out.Subject)
	out.Name = strings.TrimSpace(out.Name)
	out.PreferredUsername = strings.TrimSpace(out.PreferredUsername)
	out.Picture = strings.TrimSpace(out.Picture)
	out.Email = strings.ToLower(strings.TrimSpace(out.Email))
	return out, nil
}

// VerifyIDToken 使用上游 JWKS 校验 ID Token 的 ES256 签名、iss、aud、azp、exp/nbf、token_type 与 nonce。
func (c *Client) VerifyIDToken(ctx context.Context, rawJWT, expectedNonce string) (IDTokenClaims, error) {
	if !c.Enabled() {
		return IDTokenClaims{}, ErrDisabled
	}
	header, payloadBytes, err := c.verifyJWTSignature(ctx, rawJWT)
	if err != nil {
		return IDTokenClaims{}, err
	}
	if header.Typ != "" && !strings.EqualFold(header.Typ, "JWT") {
		return IDTokenClaims{}, fmt.Errorf("%w: unexpected typ %q", ErrInvalidClaims, header.Typ)
	}

	var raw struct {
		Issuer            string          `json:"iss"`
		Subject           string          `json:"sub"`
		Audience          json.RawMessage `json:"aud"`
		AuthorizedParty   string          `json:"azp"`
		ExpiresAt         int64           `json:"exp"`
		NotBefore         *int64          `json:"nbf"`
		Nonce             string          `json:"nonce"`
		SID               string          `json:"sid"`
		TokenType         string          `json:"token_type"`
		Email             string          `json:"email"`
		EmailVerified     bool            `json:"email_verified"`
		Name              string          `json:"name"`
		PreferredUsername string          `json:"preferred_username"`
		Picture           string          `json:"picture"`
	}
	if err := json.Unmarshal(payloadBytes, &raw); err != nil {
		return IDTokenClaims{}, fmt.Errorf("%w: parse payload", ErrInvalidTokenFormat)
	}
	auds, err := parseAudience(raw.Audience)
	if err != nil {
		return IDTokenClaims{}, fmt.Errorf("%w: invalid aud", ErrInvalidClaims)
	}
	now := c.nowFn()
	if err := c.validateStandardClaims(raw.Issuer, auds, raw.AuthorizedParty, raw.ExpiresAt, raw.NotBefore, now); err != nil {
		return IDTokenClaims{}, err
	}
	if strings.TrimSpace(raw.Subject) == "" {
		return IDTokenClaims{}, fmt.Errorf("%w: empty sub", ErrInvalidClaims)
	}
	if raw.TokenType != "" && raw.TokenType != "id" {
		return IDTokenClaims{}, fmt.Errorf("%w: unexpected token_type", ErrInvalidClaims)
	}
	if expectedNonce == "" || subtle.ConstantTimeCompare([]byte(raw.Nonce), []byte(expectedNonce)) != 1 {
		return IDTokenClaims{}, fmt.Errorf("%w: nonce mismatch", ErrInvalidClaims)
	}

	return IDTokenClaims{
		Issuer:            strings.TrimRight(strings.TrimSpace(raw.Issuer), "/"),
		Subject:           strings.TrimSpace(raw.Subject),
		Audience:          auds,
		Nonce:             raw.Nonce,
		SID:               strings.TrimSpace(raw.SID),
		TokenType:         raw.TokenType,
		Email:             strings.ToLower(strings.TrimSpace(raw.Email)),
		EmailVerified:     raw.EmailVerified,
		Name:              strings.TrimSpace(raw.Name),
		PreferredUsername: strings.TrimSpace(raw.PreferredUsername),
		Picture:           strings.TrimSpace(raw.Picture),
		ExpiresAt:         time.Unix(raw.ExpiresAt, 0).UTC(),
	}, nil
}

// VerifyLogoutToken 严格执行 OIDC Back-Channel Logout 1.0 六项前置校验（不含共享 jti 消费，由应用用例原子落库完成）：
// 1. ES256 验签且 header.typ 必须等于 logout+jwt；
// 2. iss、aud、exp、nbf 合法且 jti 非空；
// 3. events 包含 http://schemas.openid.net/event/backchannel-logout 对象；
// 4. 载荷 JSON 严禁出现 nonce 键（含空值或 null）；
// 5. sub 或 sid 至少存在其一。
func (c *Client) VerifyLogoutToken(ctx context.Context, rawJWT string) (LogoutTokenClaims, error) {
	if !c.Enabled() {
		return LogoutTokenClaims{}, ErrDisabled
	}
	header, payloadBytes, err := c.verifyJWTSignature(ctx, rawJWT)
	if err != nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: %w", ErrLogoutTokenInvalid, err)
	}
	if header.Typ != "logout+jwt" {
		return LogoutTokenClaims{}, fmt.Errorf("%w: header typ must be logout+jwt", ErrLogoutTokenInvalid)
	}

	// 检查原始键集合以禁止任意形态的 nonce 字段出现。
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(payloadBytes, &rawMap); err != nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: parse payload map", ErrLogoutTokenInvalid)
	}
	if _, hasNonce := rawMap["nonce"]; hasNonce {
		return LogoutTokenClaims{}, fmt.Errorf("%w: nonce claim is forbidden", ErrLogoutTokenInvalid)
	}

	var raw struct {
		Issuer    string                     `json:"iss"`
		Subject   string                     `json:"sub"`
		SID       string                     `json:"sid"`
		JTI       string                     `json:"jti"`
		Audience  json.RawMessage            `json:"aud"`
		ExpiresAt int64                      `json:"exp"`
		NotBefore *int64                     `json:"nbf"`
		Events    map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(payloadBytes, &raw); err != nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: parse payload", ErrLogoutTokenInvalid)
	}
	auds, err := parseAudience(raw.Audience)
	if err != nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: invalid aud", ErrLogoutTokenInvalid)
	}
	now := c.nowFn()
	if err := c.validateStandardClaims(raw.Issuer, auds, "", raw.ExpiresAt, raw.NotBefore, now); err != nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: %w", ErrLogoutTokenInvalid, err)
	}
	if strings.TrimSpace(raw.JTI) == "" {
		return LogoutTokenClaims{}, fmt.Errorf("%w: empty jti", ErrLogoutTokenInvalid)
	}
	eventVal, ok := raw.Events[backchannelEventURI]
	if !ok {
		return LogoutTokenClaims{}, fmt.Errorf("%w: missing backchannel-logout event", ErrLogoutTokenInvalid)
	}
	var eventObj map[string]any
	if err := json.Unmarshal(eventVal, &eventObj); err != nil || eventObj == nil {
		return LogoutTokenClaims{}, fmt.Errorf("%w: backchannel-logout event must be a JSON object", ErrLogoutTokenInvalid)
	}
	sub := strings.TrimSpace(raw.Subject)
	sid := strings.TrimSpace(raw.SID)
	if sub == "" && sid == "" {
		return LogoutTokenClaims{}, fmt.Errorf("%w: either sub or sid is required", ErrLogoutTokenInvalid)
	}

	return LogoutTokenClaims{
		Issuer:    strings.TrimRight(strings.TrimSpace(raw.Issuer), "/"),
		Subject:   sub,
		SID:       sid,
		JTI:       strings.TrimSpace(raw.JTI),
		Audience:  auds,
		ExpiresAt: time.Unix(raw.ExpiresAt, 0).UTC(),
	}, nil
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	KID string `json:"kid"`
}

func (c *Client) verifyJWTSignature(ctx context.Context, rawJWT string) (jwtHeader, []byte, error) {
	parts := strings.Split(strings.TrimSpace(rawJWT), ".")
	if len(parts) != 3 {
		return jwtHeader{}, nil, ErrInvalidTokenFormat
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return jwtHeader{}, nil, ErrInvalidTokenFormat
	}
	var header jwtHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return jwtHeader{}, nil, ErrInvalidTokenFormat
	}
	if header.Alg != "ES256" {
		return jwtHeader{}, nil, fmt.Errorf("%w: %s", ErrUnsupportedAlg, header.Alg)
	}
	if strings.TrimSpace(header.KID) == "" {
		return jwtHeader{}, nil, ErrUnknownKeyID
	}

	pubKey, err := c.resolveECPublicKey(ctx, header.KID)
	if err != nil {
		return jwtHeader{}, nil, err
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) != 64 {
		return jwtHeader{}, nil, ErrInvalidSignature
	}
	r := new(big.Int).SetBytes(sigBytes[:32])
	s := new(big.Int).SetBytes(sigBytes[32:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pubKey, digest[:], r, s) {
		return jwtHeader{}, nil, ErrInvalidSignature
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtHeader{}, nil, ErrInvalidTokenFormat
	}
	return header, payloadBytes, nil
}

func (c *Client) resolveECPublicKey(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	now := c.nowFn()
	c.mu.RLock()
	if now.Before(c.jwksExpireAt) {
		if pub, ok := c.jwksKeys[kid]; ok {
			c.mu.RUnlock()
			return pub, nil
		}
	}
	canForceRefresh := c.lastJWKSForceAt.IsZero() || now.Sub(c.lastJWKSForceAt) >= jwksForceCooldown
	c.mu.RUnlock()

	if !canForceRefresh {
		return nil, ErrUnknownKeyID
	}
	if err := c.refreshJWKS(ctx, now); err != nil {
		return nil, err
	}

	c.mu.RLock()
	pub, ok := c.jwksKeys[kid]
	c.mu.RUnlock()
	if !ok {
		return nil, ErrUnknownKeyID
	}
	return pub, nil
}

func (c *Client) refreshJWKS(ctx context.Context, now time.Time) error {
	doc, err := c.Discovery(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.JWKSURI, nil)
	if err != nil {
		return fmt.Errorf("build jwks request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch jwks: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch jwks status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return fmt.Errorf("read jwks body: %w", err)
	}
	if len(body) > maxResponseBodyBytes {
		return errors.New("oidc: jwks response too large")
	}

	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			KID string `json:"kid"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &jwks); err != nil {
		return fmt.Errorf("decode jwks: %w", err)
	}

	parsed := make(map[string]*ecdsa.PublicKey, len(jwks.Keys))
	for _, k := range jwks.Keys {
		if k.Kty != "EC" || k.Crv != "P-256" || strings.TrimSpace(k.KID) == "" {
			continue
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Alg != "" && k.Alg != "ES256" {
			continue
		}
		xBytes, xErr := base64.RawURLEncoding.DecodeString(k.X)
		yBytes, yErr := base64.RawURLEncoding.DecodeString(k.Y)
		if xErr != nil || yErr != nil || len(xBytes) == 0 || len(yBytes) == 0 || len(xBytes) > 32 || len(yBytes) > 32 {
			continue
		}
		uncompressed := make([]byte, 65)
		uncompressed[0] = 0x04
		copy(uncompressed[1+(32-len(xBytes)):33], xBytes)
		copy(uncompressed[33+(32-len(yBytes)):65], yBytes)
		pub, pErr := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), uncompressed)
		if pErr != nil {
			continue
		}
		parsed[k.KID] = pub
	}

	c.mu.Lock()
	c.jwksKeys = parsed
	c.jwksExpireAt = now.Add(jwksCacheTTL)
	c.lastJWKSForceAt = now
	c.mu.Unlock()
	return nil
}

func (c *Client) validateStandardClaims(iss string, auds []string, azp string, exp int64, nbf *int64, now time.Time) error {
	if strings.TrimRight(strings.TrimSpace(iss), "/") != c.cfg.Issuer {
		return fmt.Errorf("%w: iss mismatch", ErrInvalidClaims)
	}
	audMatched := false
	for _, a := range auds {
		if a == c.cfg.ClientID {
			audMatched = true
			break
		}
	}
	if !audMatched {
		return fmt.Errorf("%w: aud mismatch", ErrInvalidClaims)
	}
	if len(auds) > 1 && azp != "" && azp != c.cfg.ClientID {
		return fmt.Errorf("%w: azp mismatch", ErrInvalidClaims)
	}
	if exp <= 0 {
		return fmt.Errorf("%w: missing exp", ErrInvalidClaims)
	}
	if now.After(time.Unix(exp, 0).UTC().Add(jwtClockSkewTolerance)) {
		return fmt.Errorf("%w: token expired", ErrInvalidClaims)
	}
	if nbf != nil && now.Add(jwtClockSkewTolerance).Before(time.Unix(*nbf, 0).UTC()) {
		return fmt.Errorf("%w: token not yet valid", ErrInvalidClaims)
	}
	return nil
}

func parseAudience(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty aud")
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if strings.TrimSpace(single) == "" {
			return nil, errors.New("empty aud string")
		}
		return []string{single}, nil
	}
	var multi []string
	if err := json.Unmarshal(raw, &multi); err == nil && len(multi) > 0 {
		return multi, nil
	}
	return nil, errors.New("invalid aud json")
}

// buildClientSecretBasicHeader 按 RFC 6749 §2.3.1 构造 Basic 认证头（URL 编码后再 Base64）。
func buildClientSecretBasicHeader(clientID, clientSecret string) string {
	creds := url.QueryEscape(clientID) + ":" + url.QueryEscape(clientSecret)
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(creds))
}
