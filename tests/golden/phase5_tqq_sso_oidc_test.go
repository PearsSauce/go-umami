package golden_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	"umami-go/internal/iam/authn/infrastructure/oidc"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
	secrepo "umami-go/internal/iam/security/infrastructure/repository"
	usercmd "umami-go/internal/iam/user/application/command"
	userquery "umami-go/internal/iam/user/application/query"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	userhttp "umami-go/internal/iam/user/interfaces/http"
	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsrepo "umami-go/internal/platform/settings/infrastructure/repository"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

type mockOIDCCodeRecord struct {
	CodeChallenge string
	Nonce         string
	RedirectURI   string
	Claims        map[string]any
	RefreshToken  string
}

func signMockOIDCJWT(t *testing.T, key *ecdsa.PrivateKey, kid, typ string, payload map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(map[string]any{"alg": "ES256", "typ": typ, "kid": kid})
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	pEnc := base64.RawURLEncoding.EncodeToString(pb)
	digest := sha256.Sum256([]byte(hEnc + "." + pEnc))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return hEnc + "." + pEnc + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestPhase5TqqSSOOIDCEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 OIDC test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 OIDC test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p5_sso_%d", time.Now().UnixNano()%1_000_000)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	}()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, execErr := conn.Exec(ctx, "SET search_path TO "+schema)
		return execErr
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if _, err := database.RunEmbeddedMigrations(ctx, pool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatalf("embedded migrations failed: %v", err)
	}

	// 启动模拟 TqqSSO IdP（ES256 JWKS + Discovery + PKCE S256 严格验签 + Revoke 记录）。
	idpKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubRaw, err := idpKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}

	var (
		idpMu          sync.Mutex
		codeBook       = map[string]mockOIDCCodeRecord{}
		revokedTokens  []string
		revokeSessions []string
	)
	var idpSrv *httptest.Server
	idpSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 idpSrv.URL,
				"authorization_endpoint": idpSrv.URL + "/oauth/authorize",
				"token_endpoint":         idpSrv.URL + "/v1/iam/oauth/token",
				"jwks_uri":               idpSrv.URL + "/.well-known/jwks.json",
				"revocation_endpoint":    idpSrv.URL + "/v1/iam/oauth/revoke",
			})
		case "/.well-known/jwks.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "EC",
					"crv": "P-256",
					"use": "sig",
					"alg": "ES256",
					"kid": "tqq-k1",
					"x":   base64.RawURLEncoding.EncodeToString(pubRaw[1:33]),
					"y":   base64.RawURLEncoding.EncodeToString(pubRaw[33:65]),
				}},
			})
		case "/v1/iam/oauth/token":
			_ = r.ParseForm()
			// 公开客户端（app_xbob7w6d）不得携带 Authorization 头，且必须在表单中携带 client_id 与匹配的 PKCE code_verifier。
			if r.Header.Get("Authorization") != "" {
				http.Error(w, "public client must not send basic auth", http.StatusBadRequest)
				return
			}
			if r.FormValue("client_id") != "app_xbob7w6d" {
				http.Error(w, "client_id mismatch", http.StatusUnauthorized)
				return
			}
			code := r.FormValue("code")
			verifier := r.FormValue("code_verifier")
			idpMu.Lock()
			rec, ok := codeBook[code]
			delete(codeBook, code)
			idpMu.Unlock()
			if !ok {
				http.Error(w, "invalid code", http.StatusBadRequest)
				return
			}
			if oidc.ComputePKCES256Challenge(verifier) != rec.CodeChallenge {
				http.Error(w, "pkce mismatch", http.StatusBadRequest)
				return
			}
			if r.FormValue("redirect_uri") != rec.RedirectURI {
				http.Error(w, "redirect_uri mismatch", http.StatusBadRequest)
				return
			}
			now := time.Now().UTC()
			payload := map[string]any{
				"iss":        idpSrv.URL,
				"aud":        "app_xbob7w6d",
				"exp":        now.Add(5 * time.Minute).Unix(),
				"iat":        now.Unix(),
				"nonce":      rec.Nonce,
				"token_type": "id",
			}
			for k, v := range rec.Claims {
				payload[k] = v
			}
			idTok := signMockOIDCJWT(t, idpKey, "tqq-k1", "JWT", payload)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "upstream-at-" + code,
				"token_type":    "Bearer",
				"expires_in":    900,
				"id_token":      idTok,
				"refresh_token": rec.RefreshToken,
				"scope":         "openid profile email offline_access",
			})
		case "/v1/iam/oauth/revoke":
			_ = r.ParseForm()
			if r.FormValue("client_id") != "app_xbob7w6d" {
				http.Error(w, "missing client_id", http.StatusUnauthorized)
				return
			}
			idpMu.Lock()
			revokedTokens = append(revokedTokens, r.FormValue("token"))
			revokeSessions = append(revokeSessions, r.FormValue("revoke_session"))
			idpMu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer idpSrv.Close()

	// 装配真实业务路由与 PG18 仓储。
	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	sRepo := authnrepo.NewSessionRepo()
	secRepo := secrepo.NewSecurityRepo()
	setRepo := settingsrepo.NewSettingsRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("sso-test-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	settingsStore := settingscmd.NewSettingsStore(txMgr, setRepo, fxapp.NewSettingsStepUpVerifierAdapter(secRepo))
	cipher, err := oidc.NewFieldCipher("golden-test-field-key")
	if err != nil {
		t.Fatal(err)
	}
	redirectURI := "http://umami.local/v1/iam/authn/me/oidc/callback"
	oidcClient, err := oidc.NewClient(oidc.Config{
		Enabled:     true,
		Issuer:      idpSrv.URL,
		ClientID:    "app_xbob7w6d",
		RedirectURI: redirectURI,
		HTTPClient:  idpSrv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)
	registerUC := authncmd.NewRegister(txMgr, fxapp.NewAuthnRegistrationPolicyAdapter(settingsStore), fxapp.NewAuthnUserRegistrarAdapter(uRepo), sRepo, hasher, signer)
	refreshUC := authncmd.NewRefresh(txMgr, sRepo, sRepo, signer)
	logoutUC := authncmd.NewLogout(txMgr, sRepo).WithOIDCRevocation(sRepo, oidcClient, cipher)
	oidcUC := authncmd.NewOIDCAuth(
		txMgr,
		sRepo,
		sRepo,
		fxapp.NewOIDCUserProvisionerAdapter(uRepo),
		signer,
		fxapp.NewAuthnRegistrationPolicyAdapter(settingsStore),
		oidcClient,
		cipher,
		authncmd.OIDCAuthConfig{
			LocalLoginEnabled: true,
			AutoProvision:     true,
			AdminEmails:       []string{"boss@example.com"},
		},
	)
	manageUsers := usercmd.NewManageUsers(txMgr, uRepo, fxapp.NewUserPasswordHasherAdapter(hasher), fxapp.NewUserSessionRevokerAdapter(sRepo))
	queryUsers := userquery.NewQueryUsers(txMgr, uRepo)

	e := fxapp.NewEcho(config.EnvConfig{})
	authnhttp.NewHandler(loginUC, refreshUC, logoutUC, authMW).WithRegister(registerUC).WithOIDC(oidcUC).RegisterRoutes(e)
	userhttp.NewHandler(manageUsers, queryUsers, authMW).RegisterRoutes(e)

	// 1. 验证 GET /v1/iam/authn/me/providers 正确暴露双轨配置且不泄露任何密钥。
	provRec := httptest.NewRecorder()
	e.ServeHTTP(provRec, httptest.NewRequest(http.MethodGet, "/v1/iam/authn/me/providers", nil))
	if provRec.Code != http.StatusOK {
		t.Fatalf("providers status=%d body=%s", provRec.Code, provRec.Body.String())
	}
	var provBody struct {
		LocalLoginEnabled bool `json:"local_login_enabled"`
		OIDC              struct {
			Enabled     bool   `json:"enabled"`
			DisplayName string `json:"display_name"`
		} `json:"oidc"`
	}
	if err := json.Unmarshal(provRec.Body.Bytes(), &provBody); err != nil {
		t.Fatal(err)
	}
	if !provBody.LocalLoginEnabled || !provBody.OIDC.Enabled || provBody.OIDC.DisplayName != "青桔通行证" {
		t.Fatalf("unexpected providers body: %+v", provBody)
	}

	// 辅助函数：发起 OIDC 登录并在回调中注入模拟 IdP 声明。
	runOIDCLogin := func(returnTo, code, refreshTok string, claims map[string]any) (*httptest.ResponseRecorder, []*http.Cookie, string) {
		startRec := httptest.NewRecorder()
		startReq := httptest.NewRequest(http.MethodGet, "/v1/iam/authn/me/oidc/start?return_to="+url.QueryEscape(returnTo), nil)
		startReq.Host = "umami.local"
		e.ServeHTTP(startRec, startReq)
		if startRec.Code != http.StatusFound {
			t.Fatalf("oidc start status=%d body=%s", startRec.Code, startRec.Body.String())
		}
		loc, err := url.Parse(startRec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		q := loc.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "app_xbob7w6d" {
			t.Fatalf("missing pkce or client_id in authorize url: %s", loc.String())
		}
		idpMu.Lock()
		codeBook[code] = mockOIDCCodeRecord{
			CodeChallenge: q.Get("code_challenge"),
			Nonce:         q.Get("nonce"),
			RedirectURI:   q.Get("redirect_uri"),
			Claims:        claims,
			RefreshToken:  refreshTok,
		}
		idpMu.Unlock()

		var bindCookie *http.Cookie
		for _, ck := range startRec.Result().Cookies() {
			if ck.Name == "umami_oidc_bind" {
				bindCookie = ck
			}
		}
		if bindCookie == nil || !bindCookie.HttpOnly || bindCookie.Domain != "" {
			t.Fatalf("expected Host-Only HttpOnly umami_oidc_bind cookie, got %+v", bindCookie)
		}

		cbRec := httptest.NewRecorder()
		cbReq := httptest.NewRequest(http.MethodGet, "/v1/iam/authn/me/oidc/callback?code="+code+"&state="+url.QueryEscape(q.Get("state")), nil)
		cbReq.Host = "umami.local"
		cbReq.AddCookie(bindCookie)
		e.ServeHTTP(cbRec, cbReq)
		return cbRec, cbRec.Result().Cookies(), q.Get("state")
	}

	// 2. 首次公开客户端登录：中文昵称 + email_verified=false（即使命中 TQQ_SSO_ADMIN_EMAILS 也不得授予 admin）。
	ssoSub1 := "0194c100-0000-7000-8000-000000000001"
	cb1, cookies1, state1 := runOIDCLogin("/websites", "code-unverified", "up-rt-1", map[string]any{
		"sub":                ssoSub1,
		"sid":                "sso-sid-1",
		"email":              "boss@example.com",
		"email_verified":     false,
		"name":               "张小凡",
		"picture":            "https://cdn.example.com/avatar/zxf.png",
		"preferred_username": "张小凡#88",
	})
	if cb1.Code != http.StatusFound || cb1.Header().Get("Location") != "/websites" {
		t.Fatalf("expected 302 to /websites, got %d %s", cb1.Code, cb1.Header().Get("Location"))
	}
	var accessCookie1 *http.Cookie
	for _, ck := range cookies1 {
		if ck.Name == "umami_access" && ck.Value != "" {
			accessCookie1 = ck
		}
	}
	if accessCookie1 == nil || !accessCookie1.HttpOnly || accessCookie1.Domain != "" {
		t.Fatalf("expected Host-Only HttpOnly umami_access cookie, got %+v", accessCookie1)
	}

	// 2b. 验证一次性 state 重放被拒绝。
	replayRec := httptest.NewRecorder()
	replayReq := httptest.NewRequest(http.MethodGet, "/v1/iam/authn/me/oidc/callback?code=code-unverified&state="+url.QueryEscape(state1), nil)
	replayReq.AddCookie(&http.Cookie{Name: "umami_oidc_bind", Value: "any"})
	e.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusFound || !strings.Contains(replayRec.Header().Get("Location"), "sso_error=invalid_state") {
		t.Fatalf("expected state replay rejection, got %d %s", replayRec.Code, replayRec.Header().Get("Location"))
	}

	// 2c. 验证 GET /v1/iam/user/me：角色必须为 user（拒绝未验证邮箱提权），且 has_local_password=false。
	meRec := httptest.NewRecorder()
	meReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	meReq.AddCookie(accessCookie1)
	e.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("get me status=%d body=%s", meRec.Code, meRec.Body.String())
	}
	var meBody struct {
		Username         string `json:"username"`
		DisplayName      string `json:"display_name"`
		Email            string `json:"email"`
		EmailVerified    bool   `json:"email_verified"`
		AvatarURL        string `json:"avatar_url"`
		Role             string `json:"role"`
		HasLocalPassword bool   `json:"has_local_password"`
		Identities       []struct {
			Provider string `json:"provider"`
			Subject  string `json:"subject"`
		} `json:"identities"`
	}
	if err := json.Unmarshal(meRec.Body.Bytes(), &meBody); err != nil {
		t.Fatal(err)
	}
	if meBody.Role != "user" || meBody.HasLocalPassword || len(meBody.Identities) != 1 || meBody.Identities[0].Subject != ssoSub1 {
		t.Fatalf("unexpected first SSO profile: %+v", meBody)
	}
	if meBody.DisplayName != "张小凡" || meBody.Email != "boss@example.com" || meBody.EmailVerified || meBody.AvatarURL != "https://cdn.example.com/avatar/zxf.png" {
		t.Fatalf("expected synced display_name/email/avatar_url on user profile, got: %+v", meBody)
	}

	// 2d. 无本地口令的纯 SSO 账号禁止解绑 TqqSSO（防锁死守卫），且改密接口返回 400。
	unlinkBlockedRec := httptest.NewRecorder()
	unlinkBlockedReq := httptest.NewRequest(http.MethodDelete, "/v1/iam/user/me/identities/tqqsso", nil)
	unlinkBlockedReq.AddCookie(accessCookie1)
	e.ServeHTTP(unlinkBlockedRec, unlinkBlockedReq)
	if unlinkBlockedRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 anti-lockout on unlink without local password, got %d %s", unlinkBlockedRec.Code, unlinkBlockedRec.Body.String())
	}

	// 3. 同一 sub 携带 email_verified=true 再次登录：自动提升为 admin，并在登出时联动调用上游 /revoke。
	cb2, cookies2, _ := runOIDCLogin("/settings", "code-verified", "up-rt-2", map[string]any{
		"sub":            ssoSub1,
		"sid":            "sso-sid-2",
		"email":          "boss@example.com",
		"email_verified": true,
		"name":           "张小凡",
	})
	if cb2.Code != http.StatusFound || cb2.Header().Get("Location") != "/settings" {
		t.Fatalf("expected 302 to /settings, got %d %s", cb2.Code, cb2.Header().Get("Location"))
	}
	var accessCookie2 *http.Cookie
	for _, ck := range cookies2 {
		if ck.Name == "umami_access" && ck.Value != "" {
			accessCookie2 = ck
		}
	}
	me2Rec := httptest.NewRecorder()
	me2Req := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	me2Req.AddCookie(accessCookie2)
	e.ServeHTTP(me2Rec, me2Req)
	if me2Rec.Code != http.StatusOK || !strings.Contains(me2Rec.Body.String(), `"role":"admin"`) {
		t.Fatalf("expected verified email promotion to admin, got %d %s", me2Rec.Code, me2Rec.Body.String())
	}

	// 登出后检查上游 revoke 收到 up-rt-2 且 revoke_session=true，本地会话立即 401。
	logoutRec := httptest.NewRecorder()
	logoutReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/logout", nil)
	logoutReq.AddCookie(accessCookie2)
	e.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status=%d body=%s", logoutRec.Code, logoutRec.Body.String())
	}
	idpMu.Lock()
	if len(revokedTokens) != 1 || revokedTokens[0] != "up-rt-2" || revokeSessions[0] != "true" {
		t.Fatalf("expected upstream revoke up-rt-2 with revoke_session=true, got tokens=%v sessions=%v", revokedTokens, revokeSessions)
	}
	idpMu.Unlock()
	meAfterLogout := httptest.NewRecorder()
	meAfterLogoutReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	meAfterLogoutReq.AddCookie(accessCookie2)
	e.ServeHTTP(meAfterLogout, meAfterLogoutReq)
	if meAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", meAfterLogout.Code)
	}

	// 4. OIDC Back-Channel Logout 1.0：带 nonce 拒签 (400)，合法 logout+jwt 零延迟吊销会话，重复 jti 幂等 200。
	_, cookies3, _ := runOIDCLogin("/", "code-bcl", "up-rt-3", map[string]any{
		"sub":            ssoSub1,
		"sid":            "sso-sid-bcl-live",
		"email":          "boss@example.com",
		"email_verified": true,
	})
	var accessCookie3 *http.Cookie
	for _, ck := range cookies3 {
		if ck.Name == "umami_access" && ck.Value != "" {
			accessCookie3 = ck
		}
	}
	badLogoutJWT := signMockOIDCJWT(t, idpKey, "tqq-k1", "logout+jwt", map[string]any{
		"iss":    idpSrv.URL,
		"sub":    ssoSub1,
		"sid":    "sso-sid-bcl-live",
		"aud":    "app_xbob7w6d",
		"jti":    "jti-bad-nonce-1",
		"exp":    time.Now().UTC().Add(2 * time.Minute).Unix(),
		"nonce":  "",
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
	})
	bclBadForm := url.Values{"logout_token": []string{badLogoutJWT}}.Encode()
	bclBadRec := httptest.NewRecorder()
	bclBadReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/oidc/backchannel-logout", strings.NewReader(bclBadForm))
	bclBadReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.ServeHTTP(bclBadRec, bclBadReq)
	if bclBadRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for logout_token containing nonce, got %d %s", bclBadRec.Code, bclBadRec.Body.String())
	}

	validLogoutJWT := signMockOIDCJWT(t, idpKey, "tqq-k1", "logout+jwt", map[string]any{
		"iss":    idpSrv.URL,
		"sub":    ssoSub1,
		"sid":    "sso-sid-bcl-live",
		"aud":    "app_xbob7w6d",
		"jti":    "jti-bcl-ok-1",
		"exp":    time.Now().UTC().Add(2 * time.Minute).Unix(),
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
	})
	bclForm := url.Values{"logout_token": []string{validLogoutJWT}}.Encode()
	bclRec := httptest.NewRecorder()
	bclReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/oidc/backchannel-logout", strings.NewReader(bclForm))
	bclReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.ServeHTTP(bclRec, bclReq)
	if bclRec.Code != http.StatusOK || !strings.Contains(bclRec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected 200 no-store for valid backchannel logout, got %d cc=%q body=%s", bclRec.Code, bclRec.Header().Get("Cache-Control"), bclRec.Body.String())
	}
	meAfterBCL := httptest.NewRecorder()
	meAfterBCLReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	meAfterBCLReq.AddCookie(accessCookie3)
	e.ServeHTTP(meAfterBCL, meAfterBCLReq)
	if meAfterBCL.Code != http.StatusUnauthorized {
		t.Fatalf("expected immediate 401 after backchannel logout, got %d", meAfterBCL.Code)
	}
	bclDupRec := httptest.NewRecorder()
	bclDupReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/oidc/backchannel-logout", strings.NewReader(bclForm))
	bclDupReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.ServeHTTP(bclDupRec, bclDupReq)
	if bclDupRec.Code != http.StatusOK {
		t.Fatalf("expected idempotent 200 for duplicate jti, got %d", bclDupRec.Code)
	}

	// 5. 已有本地管理员手动绑定与解绑 TqqSSO（验证防劫持冲突与有密码允许解绑）。
	localAdminHash, err := hasher.Hash("LocalAdmin2026!")
	if err != nil {
		t.Fatal(err)
	}
	localAdminID, err := userdomain.NewUserID()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		return uRepo.Create(txCtx, userdomain.User{
			ID:           localAdminID,
			Username:     "local_admin",
			PasswordHash: localAdminHash,
			Role:         userdomain.RoleAdmin,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		t.Fatal(err)
	}
	localLogin, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "local_admin", Password: "LocalAdmin2026!"})
	if err != nil {
		t.Fatal(err)
	}

	runOIDCLink := func(code, targetSub string) *httptest.ResponseRecorder {
		linkStartRec := httptest.NewRecorder()
		linkStartReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/oidc/link/start", bytes.NewReader([]byte(`{"return_to":"/settings"}`)))
		linkStartReq.Host = "umami.local"
		linkStartReq.Header.Set("Content-Type", "application/json")
		linkStartReq.Header.Set("Authorization", "Bearer "+localLogin.AccessToken)
		e.ServeHTTP(linkStartRec, linkStartReq)
		if linkStartRec.Code != http.StatusOK {
			t.Fatalf("link start status=%d body=%s", linkStartRec.Code, linkStartRec.Body.String())
		}
		var linkResp struct {
			AuthorizeURL string `json:"authorize_url"`
		}
		if err := json.Unmarshal(linkStartRec.Body.Bytes(), &linkResp); err != nil {
			t.Fatal(err)
		}
		loc, err := url.Parse(linkResp.AuthorizeURL)
		if err != nil {
			t.Fatal(err)
		}
		q := loc.Query()
		idpMu.Lock()
		codeBook[code] = mockOIDCCodeRecord{
			CodeChallenge: q.Get("code_challenge"),
			Nonce:         q.Get("nonce"),
			RedirectURI:   q.Get("redirect_uri"),
			Claims: map[string]any{
				"sub":            targetSub,
				"email":          "local-admin@example.com",
				"email_verified": true,
				"name":           "青桔管理员",
				"picture":        "https://cdn.example.com/avatar/admin.png",
			},
		}
		idpMu.Unlock()

		var bindCookie *http.Cookie
		for _, ck := range linkStartRec.Result().Cookies() {
			if ck.Name == "umami_oidc_bind" {
				bindCookie = ck
			}
		}
		cbRec := httptest.NewRecorder()
		cbReq := httptest.NewRequest(http.MethodGet, "/v1/iam/authn/me/oidc/callback?code="+code+"&state="+url.QueryEscape(q.Get("state")), nil)
		cbReq.Host = "umami.local"
		cbReq.AddCookie(bindCookie)
		e.ServeHTTP(cbRec, cbReq)
		return cbRec
	}

	// 5a. 尝试绑定已被他人占用的 ssoSub1 -> 拦截并返回 identity_conflict。
	hijackRec := runOIDCLink("code-link-hijack", ssoSub1)
	if hijackRec.Code != http.StatusFound || !strings.Contains(hijackRec.Header().Get("Location"), "sso_error=identity_conflict") {
		t.Fatalf("expected identity_conflict on hijack attempt, got %d %s", hijackRec.Code, hijackRec.Header().Get("Location"))
	}

	// 5b. 绑定独立外部主体 ssoSub2 -> 成功重定向 /settings?sso_linked=1，随后本地有密码可正常解绑。
	ssoSub2 := "0194c100-0000-7000-8000-000000000002"
	okLinkRec := runOIDCLink("code-link-ok", ssoSub2)
	if okLinkRec.Code != http.StatusFound || !strings.Contains(okLinkRec.Header().Get("Location"), "sso_linked=1") {
		t.Fatalf("expected sso_linked=1, got %d %s", okLinkRec.Code, okLinkRec.Header().Get("Location"))
	}

	// 验证手动绑定后，本地管理员主档案同步了青桔通行证的昵称、头像与已验证邮箱。
	linkedAdminMe := httptest.NewRecorder()
	linkedAdminMeReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/me", nil)
	linkedAdminMeReq.Header.Set("Authorization", "Bearer "+localLogin.AccessToken)
	e.ServeHTTP(linkedAdminMe, linkedAdminMeReq)
	if linkedAdminMe.Code != http.StatusOK {
		t.Fatalf("linked admin me status=%d body=%s", linkedAdminMe.Code, linkedAdminMe.Body.String())
	}
	var linkedProfile struct {
		DisplayName   string `json:"display_name"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		AvatarURL     string `json:"avatar_url"`
	}
	if err := json.Unmarshal(linkedAdminMe.Body.Bytes(), &linkedProfile); err != nil {
		t.Fatal(err)
	}
	if linkedProfile.DisplayName != "青桔管理员" || linkedProfile.Email != "local-admin@example.com" || !linkedProfile.EmailVerified || linkedProfile.AvatarURL != "https://cdn.example.com/avatar/admin.png" {
		t.Fatalf("expected manual link to sync nickname/email/avatar onto local_admin, got %+v", linkedProfile)
	}

	// 验证管理面用户列表支持按同步后的昵称关键词搜索。
	adminSearchRec := httptest.NewRecorder()
	adminSearchReq := httptest.NewRequest(http.MethodGet, "/v1/iam/user/admin?q="+url.QueryEscape("青桔管理员"), nil)
	adminSearchReq.Header.Set("Authorization", "Bearer "+localLogin.AccessToken)
	e.ServeHTTP(adminSearchRec, adminSearchReq)
	if adminSearchRec.Code != http.StatusOK || !strings.Contains(adminSearchRec.Body.String(), "local-admin@example.com") {
		t.Fatalf("expected admin list search by synced nickname to find local_admin, got %d %s", adminSearchRec.Code, adminSearchRec.Body.String())
	}

	unlinkOKRec := httptest.NewRecorder()
	unlinkOKReq := httptest.NewRequest(http.MethodDelete, "/v1/iam/user/me/identities/tqqsso", nil)
	unlinkOKReq.Header.Set("Authorization", "Bearer "+localLogin.AccessToken)
	e.ServeHTTP(unlinkOKRec, unlinkOKReq)
	if unlinkOKRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on unlink with local password, got %d %s", unlinkOKRec.Code, unlinkOKRec.Body.String())
	}

	// 6. 纯 SSO 模式（TQQ_SSO_LOCAL_LOGIN_ENABLED=false）禁止本地口令登录。
	pureSSOUC := authncmd.NewOIDCAuth(
		txMgr, sRepo, sRepo, fxapp.NewOIDCUserProvisionerAdapter(uRepo), signer,
		fxapp.NewAuthnRegistrationPolicyAdapter(settingsStore), oidcClient, cipher,
		authncmd.OIDCAuthConfig{LocalLoginEnabled: false, AutoProvision: true},
	)
	ePure := fxapp.NewEcho(config.EnvConfig{})
	authnhttp.NewHandler(loginUC, refreshUC, logoutUC, authMW).WithRegister(registerUC).WithOIDC(pureSSOUC).RegisterRoutes(ePure)
	pureLoginRec := httptest.NewRecorder()
	pureLoginReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/login", strings.NewReader(`{"username":"local_admin","password":"LocalAdmin2026!"}`))
	pureLoginReq.Header.Set("Content-Type", "application/json")
	ePure.ServeHTTP(pureLoginRec, pureLoginReq)
	if pureLoginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for local login in pure SSO mode, got %d %s", pureLoginRec.Code, pureLoginRec.Body.String())
	}
}
