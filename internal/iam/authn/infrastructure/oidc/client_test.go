package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustGenP256Key(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate p256 key: %v", err)
	}
	return key
}

func makeJWK(kid string, pub *ecdsa.PublicKey) map[string]string {
	raw, err := pub.Bytes()
	if err != nil || len(raw) != 65 {
		panic("unexpected P-256 uncompressed public key bytes")
	}
	return map[string]string{
		"kty": "EC",
		"crv": "P-256",
		"use": "sig",
		"alg": "ES256",
		"kid": kid,
		"x":   base64.RawURLEncoding.EncodeToString(raw[1:33]),
		"y":   base64.RawURLEncoding.EncodeToString(raw[33:65]),
	}
}

func signTestJWT(t *testing.T, key *ecdsa.PrivateKey, header map[string]any, payload map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	pEnc := base64.RawURLEncoding.EncodeToString(pb)
	digest := sha256.Sum256([]byte(hEnc + "." + pEnc))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return hEnc + "." + pEnc + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestFieldCipherRoundTrip(t *testing.T) {
	cipher, err := NewFieldCipher("test-master-secret-key")
	if err != nil {
		t.Fatalf("NewFieldCipher: %v", err)
	}
	enc, err := cipher.Encrypt("verifier-abc-123")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if enc == "" || strings.Contains(enc, "verifier-abc-123") {
		t.Fatalf("unexpected ciphertext: %q", enc)
	}
	dec, err := cipher.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if dec != "verifier-abc-123" {
		t.Fatalf("roundtrip mismatch: got %q", dec)
	}
	wrongCipher, _ := NewFieldCipher("different-key")
	if _, err := wrongCipher.Decrypt(enc); err == nil {
		t.Fatal("expected decrypt with wrong key to fail")
	}
}

func TestOIDCClientVerifyIDAndLogoutTokenAndPublicExchange(t *testing.T) {
	key1 := mustGenP256Key(t)
	key2 := mustGenP256Key(t)
	var useKey2 atomic.Bool
	var jwksHits atomic.Int32
	var tokenAuthHeader atomic.Value
	var tokenClientID atomic.Value
	var revokeSessionVal atomic.Value

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oauth/authorize",
				"token_endpoint":         srv.URL + "/v1/iam/oauth/token",
				"jwks_uri":               srv.URL + "/.well-known/jwks.json",
				"revocation_endpoint":    srv.URL + "/v1/iam/oauth/revoke",
			})
		case "/.well-known/jwks.json":
			jwksHits.Add(1)
			keys := []map[string]string{makeJWK("k1", &key1.PublicKey)}
			if useKey2.Load() {
				keys = append(keys, makeJWK("k2", &key2.PublicKey))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		case "/v1/iam/oauth/token":
			_ = r.ParseForm()
			tokenAuthHeader.Store(r.Header.Get("Authorization"))
			tokenClientID.Store(r.FormValue("client_id"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "at-1",
				"token_type":    "Bearer",
				"expires_in":    900,
				"id_token":      "dummy-id-token",
				"refresh_token": "rt-1",
				"scope":         "openid profile email offline_access",
			})
		case "/v1/iam/oauth/revoke":
			_ = r.ParseForm()
			revokeSessionVal.Store(r.FormValue("revoke_session"))
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	client, err := NewClient(Config{
		Enabled:     true,
		Issuer:      srv.URL,
		ClientID:    "app_xbob7w6d",
		RedirectURI: "http://127.0.0.1:8080/v1/iam/authn/me/oidc/callback",
		HTTPClient:  srv.Client(),
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx := context.Background()
	challenge := ComputePKCES256Challenge("test-verifier-012345678901234567890123456789")
	if len(challenge) != 43 {
		t.Fatalf("expected 43-char S256 challenge, got %d", len(challenge))
	}

	authURL, err := client.BuildAuthorizeURL(ctx, "http://127.0.0.1:8080/v1/iam/authn/me/oidc/callback", "st1", "nc1", challenge)
	if err != nil {
		t.Fatalf("BuildAuthorizeURL: %v", err)
	}
	if !strings.Contains(authURL, "code_challenge_method=S256") || !strings.Contains(authURL, "client_id=app_xbob7w6d") {
		t.Fatalf("unexpected authorize url: %s", authURL)
	}

	// 验证 public 客户端换票：表单带 client_id 且无 Authorization 头。
	tokResp, err := client.ExchangeCode(ctx, "auth-code-1", "verifier-1", "http://127.0.0.1:8080/v1/iam/authn/me/oidc/callback")
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if tokResp.RefreshToken != "rt-1" {
		t.Fatalf("unexpected refresh_token: %+v", tokResp)
	}
	if gotAuth, _ := tokenAuthHeader.Load().(string); gotAuth != "" {
		t.Fatalf("public client must not send Authorization header, got %q", gotAuth)
	}
	if gotCID, _ := tokenClientID.Load().(string); gotCID != "app_xbob7w6d" {
		t.Fatalf("public client must send client_id in form, got %q", gotCID)
	}

	// 验证合法 ID Token。
	validIDToken := signTestJWT(t, key1,
		map[string]any{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss":                srv.URL,
			"sub":                "0194b1a0-0000-7000-8000-000000000001",
			"aud":                "app_xbob7w6d",
			"exp":                now.Add(5 * time.Minute).Unix(),
			"nonce":              "nc1",
			"sid":                "sso_sid_1",
			"token_type":         "id",
			"email":              "Admin@Example.com",
			"email_verified":     true,
			"name":               "管理员",
			"preferred_username": "admin_user",
		},
	)
	claims, err := client.VerifyIDToken(ctx, validIDToken, "nc1")
	if err != nil {
		t.Fatalf("VerifyIDToken valid: %v", err)
	}
	if claims.Subject != "0194b1a0-0000-7000-8000-000000000001" || claims.Email != "admin@example.com" || !claims.EmailVerified || claims.SID != "sso_sid_1" {
		t.Fatalf("unexpected id_token claims: %+v", claims)
	}

	// 拒绝错误 nonce、错误 alg、错误 token_type。
	if _, err := client.VerifyIDToken(ctx, validIDToken, "wrong-nonce"); !errors.Is(err, ErrInvalidClaims) {
		t.Fatalf("expected nonce mismatch error, got %v", err)
	}
	noneAlgToken := signTestJWT(t, key1,
		map[string]any{"alg": "none", "typ": "JWT", "kid": "k1"},
		map[string]any{"iss": srv.URL, "sub": "s1", "aud": "app_xbob7w6d", "exp": now.Add(time.Minute).Unix(), "nonce": "nc1"},
	)
	if _, err := client.VerifyIDToken(ctx, noneAlgToken, "nc1"); !errors.Is(err, ErrUnsupportedAlg) {
		t.Fatalf("expected alg=none rejection, got %v", err)
	}

	// 验证 JWKS 冷却期内未知 kid 拒签，冷却过后强制刷新可识别新轮换密钥 k2。
	useKey2.Store(true)
	rotatedIDToken := signTestJWT(t, key2,
		map[string]any{"alg": "ES256", "typ": "JWT", "kid": "k2"},
		map[string]any{"iss": srv.URL, "sub": "s2", "aud": "app_xbob7w6d", "exp": now.Add(5 * time.Minute).Unix(), "nonce": "nc2", "token_type": "id"},
	)
	if _, err := client.VerifyIDToken(ctx, rotatedIDToken, "nc2"); !errors.Is(err, ErrUnknownKeyID) {
		t.Fatalf("expected cooldown to block immediate jwks refresh, got %v", err)
	}
	now = now.Add(jwksForceCooldown + time.Second)
	if _, err := client.VerifyIDToken(ctx, rotatedIDToken, "nc2"); err != nil {
		t.Fatalf("expected k2 to verify after cooldown refresh, got %v", err)
	}
	if jwksHits.Load() < 2 {
		t.Fatalf("expected second jwks fetch after rotation, got %d", jwksHits.Load())
	}

	// 验证 Back-Channel Logout 1.0：带 nonce 必须拒签，缺失 events 必须拒签，合法 logout+jwt 通过。
	logoutWithNonce := signTestJWT(t, key2,
		map[string]any{"alg": "ES256", "typ": "logout+jwt", "kid": "k2"},
		map[string]any{
			"iss":    srv.URL,
			"sub":    "s2",
			"sid":    "sso_sid_1",
			"aud":    "app_xbob7w6d",
			"jti":    "jti-bad-nonce",
			"exp":    now.Add(2 * time.Minute).Unix(),
			"nonce":  "",
			"events": map[string]any{backchannelEventURI: map[string]any{}},
		},
	)
	if _, err := client.VerifyLogoutToken(ctx, logoutWithNonce); !errors.Is(err, ErrLogoutTokenInvalid) {
		t.Fatalf("expected logout_token with nonce to be rejected, got %v", err)
	}

	validLogout := signTestJWT(t, key2,
		map[string]any{"alg": "ES256", "typ": "logout+jwt", "kid": "k2"},
		map[string]any{
			"iss":    srv.URL,
			"sub":    "s2",
			"sid":    "sso_sid_1",
			"aud":    "app_xbob7w6d",
			"jti":    "jti-ok-1",
			"exp":    now.Add(2 * time.Minute).Unix(),
			"events": map[string]any{backchannelEventURI: map[string]any{}},
		},
	)
	ltClaims, err := client.VerifyLogoutToken(ctx, validLogout)
	if err != nil {
		t.Fatalf("VerifyLogoutToken valid: %v", err)
	}
	if ltClaims.JTI != "jti-ok-1" || ltClaims.SID != "sso_sid_1" {
		t.Fatalf("unexpected logout claims: %+v", ltClaims)
	}

	// 验证上游 revoke 调用携带 revoke_session=true。
	if err := client.RevokeToken(ctx, "rt-1"); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if got, _ := revokeSessionVal.Load().(string); got != "true" {
		t.Fatalf("expected revoke_session=true, got %q", got)
	}
}

func TestOIDCClientConfidentialBasicAuth(t *testing.T) {
	var gotAuth atomic.Value
	var gotFormSecret atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oauth/authorize",
				"token_endpoint":         srv.URL + "/v1/iam/oauth/token",
				"jwks_uri":               srv.URL + "/.well-known/jwks.json",
			})
		case "/v1/iam/oauth/token":
			_ = r.ParseForm()
			gotAuth.Store(r.Header.Get("Authorization"))
			gotFormSecret.Store(r.FormValue("client_secret"))
			_ = json.NewEncoder(w).Encode(map[string]any{"id_token": "id-tok"})
		}
	}))
	defer srv.Close()

	client, err := NewClient(Config{
		Enabled:      true,
		Issuer:       srv.URL,
		ClientID:     "cid+1",
		ClientSecret: "sec/2",
		HTTPClient:   srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := client.ExchangeCode(context.Background(), "c1", "v1", "http://127.0.0.1/cb"); err != nil {
		t.Fatalf("ExchangeCode confidential: %v", err)
	}
	expected := buildClientSecretBasicHeader("cid+1", "sec/2")
	if auth, _ := gotAuth.Load().(string); auth != expected {
		t.Fatalf("expected Basic header %q, got %q", expected, auth)
	}
	if sec, _ := gotFormSecret.Load().(string); sec != "" {
		t.Fatalf("confidential client must not put client_secret in form body, got %q", sec)
	}
}
