package golden_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	seccmd "umami-go/internal/iam/security/application/command"
	secquery "umami-go/internal/iam/security/application/query"
	secdomain "umami-go/internal/iam/security/domain"
	seccrypto "umami-go/internal/iam/security/infrastructure/crypto"
	secrepo "umami-go/internal/iam/security/infrastructure/repository"
	sechttp "umami-go/internal/iam/security/interfaces/http"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsrepo "umami-go/internal/platform/settings/infrastructure/repository"
	settingshttp "umami-go/internal/platform/settings/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func doJSONWithHeaders(
	h http.Handler,
	method, target, body, bearer string,
	extraHeaders map[string]string,
) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPhase3Security2FAStepUpAndPlatformSettingsEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 security/settings test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 security/settings test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p3_sec_%d", time.Now().UnixNano()%1_000_000)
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

	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	sRepo := authnrepo.NewSessionRepo()
	secRepo := secrepo.NewSecurityRepo()
	setRepo := settingsrepo.NewSettingsRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("sec-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	totpCipher, err := seccrypto.NewTOTPAndFieldCipher("golden-test-field-key-2026")
	if err != nil {
		t.Fatal(err)
	}

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	sechttp.NewHandler(
		seccmd.NewManage2FA(txMgr, secRepo, totpCipher),
		secquery.NewSecurityStatusQuery(txMgr, secRepo),
		authMW,
	).RegisterRoutes(e)

	settingsStore := settingscmd.NewSettingsStore(txMgr, setRepo, fxapp.NewSettingsStepUpVerifierAdapter(secRepo))
	settingsSource := settingsStore.Source()
	settingshttp.NewHandler(settingsStore, authMW).RegisterRoutes(e)

	// 1. 建立 admin 与普通用户 regularUser。
	passHash, err := hasher.Hash("SecPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	adminID, userID := uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: adminID, Username: "sec_admin", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: userID, Username: "sec_member", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	adminTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "sec_admin", Password: "SecPass2026!"})
	memberTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "sec_member", Password: "SecPass2026!"})

	// 2. 初始 2FA 状态：未启用，available_step_up_methods 为空（不含 password）。
	stRec := doJSON(e, http.MethodGet, "/v1/iam/security/me/2fa/status", "", adminTok.AccessToken)
	if stRec.Code != http.StatusOK {
		t.Fatalf("get 2fa status failed: %d", stRec.Code)
	}
	var st secdomain.SecurityStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if st.Enabled || len(st.AvailableStepUpMethods) != 0 {
		t.Fatalf("expected disabled status with 0 step-up methods, got %+v", st)
	}

	// 3. 发起 TOTP 注册并核验落库密文不含明文密钥（AES-256-GCM 机密隔离，规范 §11.3）。
	enrollRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/2fa/enroll", `{"account":"sec_admin"}`, adminTok.AccessToken)
	if enrollRec.Code != http.StatusOK {
		t.Fatalf("enroll totp failed: %d %s", enrollRec.Code, enrollRec.Body.String())
	}
	var enroll secdomain.TOTPEnrollmentResult
	_ = json.Unmarshal(enrollRec.Body.Bytes(), &enroll)
	if enroll.Secret == "" || enroll.OTPAuthURI == "" {
		t.Fatalf("expected non-empty secret and otpauth_uri: %+v", enroll)
	}
	var rawCiphertext []byte
	if err := pool.QueryRow(ctx, `SELECT secret_ciphertext FROM iam_security_totp WHERE user_id = $1`, adminID).Scan(&rawCiphertext); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawCiphertext, []byte(enroll.Secret)) {
		t.Fatal("TOTP secret must be stored encrypted, found plaintext in database")
	}

	// 4. 输错 6 位验证码激活 2FA -> 必须经 DemoteLoginGrade 降级为 400（严禁返 401 触发整页登出）。
	if badRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/2fa/enable", `{"code":"000000"}`, adminTok.AccessToken); badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected demoted 400 on wrong TOTP code, got %d %s", badRec.Code, badRec.Body.String())
	}

	// 5. 使用正确 RFC 6238 SHA-256 6 位码激活 2FA 并拿到 8 组恢复码。
	validCode, _, err := seccrypto.GenerateCodeAt(enroll.Secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	enableRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/2fa/enable", fmt.Sprintf(`{"code":"%s"}`, validCode), adminTok.AccessToken)
	if enableRec.Code != http.StatusOK {
		t.Fatalf("enable totp failed: %d %s", enableRec.Code, enableRec.Body.String())
	}
	var enabled secdomain.TOTPEnableResult
	_ = json.Unmarshal(enableRec.Body.Bytes(), &enabled)
	if !enabled.Enabled || len(enabled.RecoveryCodes) != secdomain.RecoveryCodeCount {
		t.Fatalf("expected enabled=true with %d recovery codes, got %+v", secdomain.RecoveryCodeCount, enabled)
	}

	// 6. 校验三条安全防线：禁 password 作为 Step-Up、禁恢复码进 TOTP 路径、禁同 30s 窗口重放同一 TOTP 码。
	if rec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", `{"scene":"platform.settings.write","method":"password","code":"SecPass2026!"}`, adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("password must be rejected for step-up, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", fmt.Sprintf(`{"scene":"platform.settings.write","method":"totp","code":"%s"}`, enabled.RecoveryCodes[0]), adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("recovery code must be rejected by totp path, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", fmt.Sprintf(`{"scene":"platform.settings.write","method":"totp","code":"%s"}`, validCode), adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("replayed TOTP code in same 30s step must be rejected with 400, got %d", rec.Code)
	}

	// 7. platform.settings：普通用户 403、缺 X-Umami-Confirm 400、SSRF 内网域名 400。
	if rec := doJSON(e, http.MethodGet, "/v1/platform/settings/admin", "", memberTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin reading settings, got %d", rec.Code)
	}
	validSettingsJSON := `{
		"allow_public_registration": true,
		"default_data_retention_days": 180,
		"max_events_per_minute_per_site": 120000,
		"replay_sample_rate": 0.25,
		"allowed_webhook_domains": ["hooks.example.com"],
		"require_step_up_for_admin_writes": true
	}`
	if rec := doJSON(e, http.MethodPatch, "/v1/platform/settings/admin", validSettingsJSON, adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when missing X-Umami-Confirm header, got %d", rec.Code)
	}
	ssrfJSON := `{
		"allow_public_registration": false,
		"default_data_retention_days": 365,
		"max_events_per_minute_per_site": 60000,
		"replay_sample_rate": 0.15,
		"allowed_webhook_domains": ["169.254.169.254"],
		"require_step_up_for_admin_writes": false
	}`
	if rec := doJSONWithHeaders(e, http.MethodPatch, "/v1/platform/settings/admin", ssrfJSON, adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "platform.settings.write",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on SSRF IP webhook domain, got %d", rec.Code)
	}

	// 8. 首次保存开启 require_step_up_for_admin_writes 并核验 config.Source 保存即刻刷新。
	saveRec1 := doJSONWithHeaders(e, http.MethodPatch, "/v1/platform/settings/admin", validSettingsJSON, adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "platform.settings.write",
	})
	if saveRec1.Code != http.StatusOK {
		t.Fatalf("initial settings save failed: %d %s", saveRec1.Code, saveRec1.Body.String())
	}
	liveCfg := settingsSource()
	if liveCfg.DefaultDataRetentionDays != 180 || !liveCfg.RequireStepUpForAdminWrites || len(liveCfg.AllowedWebhookDomains) != 1 {
		t.Fatalf("expected config.Source immediate refresh after commit, got %+v", liveCfg)
	}

	// 9. 开启强制 Step-Up 后，缺票据被 400 拒绝；使用恢复码签发一次性票后成功，且同一票据不可重放！
	if rec := doJSONWithHeaders(e, http.MethodPatch, "/v1/platform/settings/admin", validSettingsJSON, adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "platform.settings.write",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when step-up required and X-Umami-Step-Up missing, got %d", rec.Code)
	}

	stepUpRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", fmt.Sprintf(`{"scene":"platform.settings.write","method":"recovery_code","code":"%s"}`, enabled.RecoveryCodes[0]), adminTok.AccessToken)
	if stepUpRec.Code != http.StatusOK {
		t.Fatalf("issue step-up via recovery code failed: %d %s", stepUpRec.Code, stepUpRec.Body.String())
	}
	var ticket settingsStepUpResp
	_ = json.Unmarshal(stepUpRec.Body.Bytes(), &ticket)

	// 同一恢复码不可复用。
	if dupCodeRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", fmt.Sprintf(`{"scene":"platform.settings.write","method":"recovery_code","code":"%s"}`, enabled.RecoveryCodes[0]), adminTok.AccessToken); dupCodeRec.Code != http.StatusBadRequest {
		t.Fatalf("used recovery code must be rejected, got %d", dupCodeRec.Code)
	}

	// 携带一次性 X-Umami-Step-Up 保存配置成功，重放同一票据立即失败！
	saveRec2 := doJSONWithHeaders(e, http.MethodPatch, "/v1/platform/settings/admin", validSettingsJSON, adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "platform.settings.write",
		"X-Umami-Step-Up": ticket.Ticket,
	})
	if saveRec2.Code != http.StatusOK {
		t.Fatalf("settings save with valid step-up failed: %d %s", saveRec2.Code, saveRec2.Body.String())
	}
	if replayRec := doJSONWithHeaders(e, http.MethodPatch, "/v1/platform/settings/admin", validSettingsJSON, adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "platform.settings.write",
		"X-Umami-Step-Up": ticket.Ticket,
	}); replayRec.Code != http.StatusBadRequest {
		t.Fatalf("replayed step-up ticket must be rejected with 400, got %d", replayRec.Code)
	}

	// 10. 使用恢复码 #1 签发停用 2FA 票据并停用 2FA。
	disableTicketRec := doJSON(e, http.MethodPost, "/v1/iam/security/me/step-up", fmt.Sprintf(`{"scene":"me.iam.security.write","method":"recovery_code","code":"%s"}`, enabled.RecoveryCodes[1]), adminTok.AccessToken)
	var disableTicket settingsStepUpResp
	_ = json.Unmarshal(disableTicketRec.Body.Bytes(), &disableTicket)

	disRec := doJSONWithHeaders(e, http.MethodPost, "/v1/iam/security/me/2fa/disable", "", adminTok.AccessToken, map[string]string{
		"X-Umami-Confirm": "me.iam.security.write",
		"X-Umami-Step-Up": disableTicket.Ticket,
	})
	if disRec.Code != http.StatusOK {
		t.Fatalf("disable 2fa failed: %d %s", disRec.Code, disRec.Body.String())
	}

	finalStRec := doJSON(e, http.MethodGet, "/v1/iam/security/me/2fa/status", "", adminTok.AccessToken)
	var finalSt secdomain.SecurityStatus
	_ = json.Unmarshal(finalStRec.Body.Bytes(), &finalSt)
	if finalSt.Enabled || finalSt.RemainingRecoveryCodes != 0 {
		t.Fatalf("expected 2FA disabled and recovery codes purged, got %+v", finalSt)
	}
}

type settingsStepUpResp struct {
	Ticket string `json:"ticket"`
	Scene  string `json:"scene"`
	Method string `json:"method"`
}
