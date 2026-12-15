package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
	secrepo "umami-go/internal/iam/security/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	usercmd "umami-go/internal/iam/user/application/command"
	userquery "umami-go/internal/iam/user/application/query"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	userhttp "umami-go/internal/iam/user/interfaces/http"
	settingscmd "umami-go/internal/platform/settings/application/command"
	settingsdomain "umami-go/internal/platform/settings/domain"
	settingsrepo "umami-go/internal/platform/settings/infrastructure/repository"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase3MultiUserManagementAndSelfRegistrationEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 multi-user test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 multi-user test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p3_usr_%d", time.Now().UnixNano()%1_000_000)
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
	tRepo := teamrepo.NewTeamRepo()
	wRepo := websiterepo.NewWebsiteRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("usr-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	settingsStore := settingscmd.NewSettingsStore(txMgr, setRepo, fxapp.NewSettingsStepUpVerifierAdapter(secRepo))

	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)
	registerUC := authncmd.NewRegister(
		txMgr,
		fxapp.NewAuthnRegistrationPolicyAdapter(settingsStore),
		fxapp.NewAuthnUserRegistrarAdapter(uRepo),
		sRepo,
		hasher,
		signer,
	)
	refreshUC := authncmd.NewRefresh(txMgr, sRepo, sRepo, signer)
	logoutUC := authncmd.NewLogout(txMgr, sRepo)

	manageUsers := usercmd.NewManageUsers(
		txMgr,
		uRepo,
		fxapp.NewUserPasswordHasherAdapter(hasher),
		fxapp.NewUserSessionRevokerAdapter(sRepo),
	)
	queryUsers := userquery.NewQueryUsers(txMgr, uRepo)

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)

	e := fxapp.NewEcho(config.EnvConfig{})
	authnhttp.NewHandler(loginUC, refreshUC, logoutUC, authMW).WithRegister(registerUC).RegisterRoutes(e)
	userhttp.NewHandler(manageUsers, queryUsers, authMW).RegisterRoutes(e)
	websitehttp.NewHandler(
		websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm),
		websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm),
		websitequery.NewListWebsites(txMgr, wRepo, teamPerm),
		authMW,
	).RegisterRoutes(e)

	// 1. 引导首任管理员并登录。
	passHash, err := hasher.Hash("AdminPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	adminID, err := userdomain.NewUserID()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		return uRepo.Create(txCtx, userdomain.User{
			ID:           adminID,
			Username:     "root_admin",
			PasswordHash: passHash,
			Role:         userdomain.RoleAdmin,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		t.Fatal(err)
	}

	adminTok, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "root_admin", Password: "AdminPass2026!"})
	if err != nil {
		t.Fatalf("admin login failed: %v", err)
	}
	if adminTok.Role != userdomain.RoleAdmin || adminTok.Username != "root_admin" {
		t.Fatalf("expected username/role in login output, got %+v", adminTok)
	}

	// 2. 管理员查询 /v1/iam/user/me 与用户列表。
	meRec := doJSON(e, http.MethodGet, "/v1/iam/user/me", "", adminTok.AccessToken)
	if meRec.Code != http.StatusOK {
		t.Fatalf("get /me failed: %d %s", meRec.Code, meRec.Body.String())
	}

	// 3. 管理员创建普通用户与只读用户，重复用户名返回 409。
	createUserRec := doJSON(e, http.MethodPost, "/v1/iam/user/admin", `{"username":"alice","password":"AlicePass2026!","role":"user"}`, adminTok.AccessToken)
	if createUserRec.Code != http.StatusOK {
		t.Fatalf("create user alice failed: %d %s", createUserRec.Code, createUserRec.Body.String())
	}
	var alice userdomain.UserView
	_ = json.Unmarshal(createUserRec.Body.Bytes(), &alice)
	if alice.ID.Version() != 7 {
		t.Fatalf("expected created user ID to be UUID v7, got v%d (%s)", alice.ID.Version(), alice.ID)
	}

	dupRec := doJSON(e, http.MethodPost, "/v1/iam/user/admin", `{"username":"alice","password":"AlicePass2026!","role":"user"}`, adminTok.AccessToken)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate username, got %d", dupRec.Code)
	}

	createViewerRec := doJSON(e, http.MethodPost, "/v1/iam/user/admin", `{"username":"viewer","password":"ViewerPass2026!","role":"view-only"}`, adminTok.AccessToken)
	if createViewerRec.Code != http.StatusOK {
		t.Fatalf("create viewer failed: %d %s", createViewerRec.Code, createViewerRec.Body.String())
	}

	// 4. 普通用户禁止访问管理面用户接口；view-only 禁止创建站点。
	aliceTok1, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "alice", Password: "AlicePass2026!", ClientID: "browser-1"})
	if err != nil {
		t.Fatal(err)
	}
	aliceTok2, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "alice", Password: "AlicePass2026!", ClientID: "browser-2"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(e, http.MethodGet, "/v1/iam/user/admin", "", aliceTok1.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin listing users, got %d", rec.Code)
	}

	viewerTok, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: "viewer", Password: "ViewerPass2026!"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(e, http.MethodPost, "/v1/workspace/website/me", `{"name":"Blocked","domain":"blocked.test","report_timezone":"UTC"}`, viewerTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for view-only creating website, got %d", rec.Code)
	}

	// 5. 已登录改密：输错当前密码必须降级 400（禁止返 401）；改密成功后吊销其他设备会话并保留当前会话。
	if rec := doJSON(e, http.MethodPatch, "/v1/iam/user/me/password", `{"current_password":"WrongPassword!","new_password":"NewAlicePass2026!"}`, aliceTok1.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected demoted 400 on wrong current password, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(e, http.MethodPatch, "/v1/iam/user/me/password", `{"current_password":"AlicePass2026!","new_password":"NewAlicePass2026!"}`, aliceTok1.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("change own password failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(e, http.MethodGet, "/v1/iam/user/me", "", aliceTok1.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("expected current session kept alive after self password change, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodGet, "/v1/iam/user/me", "", aliceTok2.AccessToken); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected other device session revoked immediately after password change, got %d", rec.Code)
	}

	// 6. 管理员停用 alice 后，其活跃会话立即在下一请求返回 401。
	if rec := doJSON(e, http.MethodPatch, "/v1/iam/user/admin/"+alice.ID.String(), `{"disabled":true}`, adminTok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("disable alice failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(e, http.MethodGet, "/v1/iam/user/me", "", aliceTok1.AccessToken); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected disabled user session revoked immediately, got %d", rec.Code)
	}

	// 7. 管理员不可停用、降权或删除自身。
	if rec := doJSON(e, http.MethodPatch, "/v1/iam/user/admin/"+adminID.String(), `{"disabled":true}`, adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when admin disables self, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodDelete, "/v1/iam/user/admin/"+adminID.String(), "", adminTok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when admin deletes self, got %d", rec.Code)
	}

	// 8. 管理员删除 alice 成功。
	if rec := doJSON(e, http.MethodDelete, "/v1/iam/user/admin/"+alice.ID.String(), "", adminTok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("delete alice failed: %d %s", rec.Code, rec.Body.String())
	}

	// 9. 公开自助注册：默认关闭返回 403；在平台运行配置开启后立即放行并签发新用户会话。
	if rec := doJSON(e, http.MethodPost, "/v1/iam/authn/me/register", `{"username":"selfreg","password":"SelfRegPass2026!"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when public registration disabled, got %d", rec.Code)
	}
	if _, err := settingsStore.HandleUpdateSettings(ctx, settingscmd.UpdateSettingsInput{
		ActorID:       adminID,
		ActorRole:     userdomain.RoleAdmin,
		ConfirmHeader: "platform.settings.write",
		Settings: settingsdomain.RuntimeSettings{
			AllowPublicRegistration:   true,
			DefaultDataRetentionDays:  365,
			MaxEventsPerMinutePerSite: 60000,
			ReplaySampleRate:          0.1,
		},
	}); err != nil {
		t.Fatalf("enable public registration failed: %v", err)
	}
	regRec := doJSON(e, http.MethodPost, "/v1/iam/authn/me/register", `{"username":"selfreg","password":"SelfRegPass2026!"}`, "")
	if regRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on enabled public registration, got %d %s", regRec.Code, regRec.Body.String())
	}
	var regOut authncmd.LoginOutput
	_ = json.Unmarshal(regRec.Body.Bytes(), &regOut)
	if regOut.PrincipalID.Version() != 7 {
		t.Fatalf("expected self-registered user ID to be UUID v7, got v%d (%s)", regOut.PrincipalID.Version(), regOut.PrincipalID)
	}
}
