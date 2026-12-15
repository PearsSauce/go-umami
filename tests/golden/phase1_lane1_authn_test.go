package golden_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
	sechttp "umami-go/internal/iam/security/interfaces/http"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventhttp "umami-go/internal/ingest/event/interfaces/http"
	eventworker "umami-go/internal/ingest/event/interfaces/worker"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase1AuthnAndLane1IngestEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. 建立隔离测试 Schema，按 AllModules 依赖顺序加载全部真实迁移文件。
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 integration test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 integration test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p1_e2e_%d", time.Now().UnixNano()%1_000_000)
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

	migrationFiles := []string{
		"../../internal/iam/user/infrastructure/repository/migrations/001_users.sql",
		"../../internal/iam/team/infrastructure/repository/migrations/001_teams.sql",
		"../../internal/iam/authn/infrastructure/repository/migrations/001_sessions.sql",
		"../../internal/workspace/website/infrastructure/repository/migrations/001_websites.sql",
		"../../internal/ingest/event/infrastructure/repository/migrations/001_ingest_events.sql",
		"../../internal/ingest/event/infrastructure/repository/migrations/002_event_batch_id.sql",
		"../../internal/ingest/event/infrastructure/repository/migrations/003_event_geo_fields.sql",
	}
	for _, mf := range migrationFiles {
		raw, rErr := os.ReadFile(mf)
		if rErr != nil {
			t.Fatalf("read migration %s: %v", mf, rErr)
		}
		upSQL := extractGooseUp(string(raw))
		if _, err := pool.Exec(ctx, upSQL); err != nil {
			t.Fatalf("apply migration %s: %v", mf, err)
		}
	}

	// 2. 装配核心依赖（全部遵循真实组合根装配拓扑）。
	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("p1-k1")
	if err != nil {
		t.Fatal(err)
	}
	verifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(verifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	throttle := sechttp.NewAuthThrottle(20, 10)
	e.Use(throttle.Middleware())

	credAdapter := fxapp.NewUserCredentialAdapter(uRepo)
	loginUC := authncmd.NewLogin(txMgr, credAdapter, sRepo, sRepo, hasher, signer)
	refreshUC := authncmd.NewRefresh(txMgr, sRepo, sRepo, signer)
	logoutUC := authncmd.NewLogout(txMgr, sRepo)
	authnhttp.NewHandler(loginUC, refreshUC, logoutUC, authMW).RegisterRoutes(e)

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	createSiteUC := websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm)
	updateSiteUC := websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm)
	deleteSiteUC := websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm)
	updateShareUC := websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm)
	assignTeamUC := websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm)
	listSiteUC := websitequery.NewListWebsites(txMgr, wRepo, teamPerm)
	websitehttp.NewHandler(createSiteUC, updateSiteUC, deleteSiteUC, updateShareUC, assignTeamUC, listSiteUC, authMW).RegisterRoutes(e)

	ringWAL, err := eventwal.Open(filepath.Join(t.TempDir(), "lane1.wal"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ringWAL.Close() }()

	siteLookup := fxapp.NewWebsiteLookupAdapter(txMgr, wRepo)
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	flusher := eventworker.NewFlusher(ringWAL, flushUC, 100, time.Second)
	eventhttp.NewHandler(siteLookup, ringWAL, "test-salt").RegisterRoutes(e)

	// 3. 写入种子管理员账号。
	passHash, err := hasher.Hash("UmamiStrong2026!")
	if err != nil {
		t.Fatal(err)
	}
	adminID := uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		return uRepo.Create(txCtx, userdomain.User{
			ID:           adminID,
			Username:     "admin",
			PasswordHash: passHash,
			Role:         "admin",
			CreatedAt:    time.Now().UTC(),
			UpdatedAt:    time.Now().UTC(),
		})
	}); err != nil {
		t.Fatalf("seed admin user: %v", err)
	}

	// 4. 错误口令登录：验证 401 LOGIN_FAILED 且事务外审计表落库 1 条失败记录。
	rec := doJSON(e, http.MethodPost, "/v1/iam/authn/me/login", `{"username":"admin","password":"WrongPassword!"}`, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: got %d body=%s", rec.Code, rec.Body.String())
	}
	var failAuditCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_auth_audit WHERE action = 'login' AND outcome = 'failed'`).Scan(&failAuditCount); err != nil {
		t.Fatal(err)
	}
	if failAuditCount != 1 {
		t.Fatalf("expected 1 outside-tx failed login audit row, got %d", failAuditCount)
	}

	// 5. 正确口令登录：验证 200、ES256 令牌与 Host-Only Cookie。
	rec = doJSON(e, http.MethodPost, "/v1/iam/authn/me/login", `{"username":"admin","password":"UmamiStrong2026!"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid login: got %d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Domain != "" || !cookies[0].HttpOnly {
		t.Fatalf("expected Host-Only HttpOnly cookie, got %+v", cookies)
	}
	var loginOut authncmd.LoginOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &loginOut); err != nil {
		t.Fatal(err)
	}

	// 6. 使用 ES256 令牌创建站点（验证三元归属中间件与 workspace.website 事务）。
	rec = doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Demo Docs","domain":"docs.example.com","report_timezone":"Asia/Shanghai"}`,
		loginOut.AccessToken,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("create website: got %d body=%s", rec.Code, rec.Body.String())
	}
	var siteResp struct {
		ID uuid.UUID `json:"ID"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteResp); err != nil || siteResp.ID == uuid.Nil {
		t.Fatalf("parse created website: %v body=%s", err, rec.Body.String())
	}

	// 6.1 验证编辑站点名称/域名/时区与软删除临时站点。
	editRec := doJSON(e, http.MethodPatch, "/v1/workspace/website/me/"+siteResp.ID.String(),
		`{"name":"Demo Docs Updated","domain":"docs-v2.example.com","report_timezone":"UTC"}`,
		loginOut.AccessToken,
	)
	if editRec.Code != http.StatusOK {
		t.Fatalf("update website: got %d body=%s", editRec.Code, editRec.Body.String())
	}
	var editedSite struct {
		Name           string `json:"Name"`
		Domain         string `json:"Domain"`
		ReportTimezone string `json:"ReportTimezone"`
	}
	if err := json.Unmarshal(editRec.Body.Bytes(), &editedSite); err != nil ||
		editedSite.Name != "Demo Docs Updated" || editedSite.Domain != "docs-v2.example.com" || editedSite.ReportTimezone != "UTC" {
		t.Fatalf("unexpected edited website: %+v body=%s", editedSite, editRec.Body.String())
	}

	tmpRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Temp Site","domain":"temp.example.com","report_timezone":"UTC"}`,
		loginOut.AccessToken,
	)
	if tmpRec.Code != http.StatusOK {
		t.Fatalf("create temp website: got %d body=%s", tmpRec.Code, tmpRec.Body.String())
	}
	var tmpSite struct {
		ID uuid.UUID `json:"ID"`
	}
	if err := json.Unmarshal(tmpRec.Body.Bytes(), &tmpSite); err != nil || tmpSite.ID == uuid.Nil {
		t.Fatalf("parse temp website: %v", err)
	}
	delRec := doJSON(e, http.MethodDelete, "/v1/workspace/website/me/"+tmpSite.ID.String(), "", loginOut.AccessToken)
	if delRec.Code != http.StatusOK {
		t.Fatalf("soft delete website: got %d body=%s", delRec.Code, delRec.Body.String())
	}
	delAgainRec := doJSON(e, http.MethodDelete, "/v1/workspace/website/me/"+tmpSite.ID.String(), "", loginOut.AccessToken)
	if delAgainRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on deleting already deleted website, got %d body=%s", delAgainRec.Code, delAgainRec.Body.String())
	}

	// 7. 泳道 1 采集：POST /api/send（正常自定义事件）+ POST /api/batch（1 合法 + 1 越界历史时间过滤）。
	sendBody := fmt.Sprintf(`{"type":"event","payload":{"website":"%s","url":"/pricing?utm_source=github","referrer":"https://news.ycombinator.com/","hostname":"docs.example.com","name":"cta_click","data":{"tier":"pro"}}}`, siteResp.ID)
	req := httptest.NewRequest(http.MethodPost, "/api/send", bytes.NewBufferString(sendBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Chrome/131.0.0.0 Safari/537.36")
	sendRec := httptest.NewRecorder()
	e.ServeHTTP(sendRec, req)
	if sendRec.Code != http.StatusOK || sendRec.Header().Get("x-umami-cache") == "" {
		t.Fatalf("/api/send failed: code=%d cache=%q body=%s", sendRec.Code, sendRec.Header().Get("x-umami-cache"), sendRec.Body.String())
	}

	oldTs := time.Now().UTC().Add(-45 * 24 * time.Hour).UnixMilli()
	batchBody := fmt.Sprintf(`[
		{"type":"event","payload":{"website":"%s","url":"/docs/start","hostname":"docs.example.com"}},
		{"type":"event","payload":{"website":"%s","url":"/ancient","hostname":"docs.example.com","timestamp":%d}}
	]`, siteResp.ID, siteResp.ID, oldTs)
	batchReq := httptest.NewRequest(http.MethodPost, "/api/batch", bytes.NewBufferString(batchBody))
	batchReq.Header.Set("Content-Type", "application/json")
	batchReq.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Chrome/131.0.0.0 Safari/537.36")
	batchRec := httptest.NewRecorder()
	e.ServeHTTP(batchRec, batchReq)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("/api/batch failed: code=%d body=%s", batchRec.Code, batchRec.Body.String())
	}
	if ringWAL.PendingCount() != 2 {
		t.Fatalf("expected 2 events buffered in RingWAL, got %d", ringWAL.PendingCount())
	}

	// 8. Flusher 单批原子落库并验证 ingest_session_seq、ingest_website_events 与 xid8 水位。
	flushed, err := flusher.FlushOnce(ctx)
	if err != nil || flushed != 2 || ringWAL.PendingCount() != 0 {
		t.Fatalf("flusher failed: flushed=%d pending=%d err=%v", flushed, ringWAL.PendingCount(), err)
	}
	var dbEvents, dbSeqs, dbWatermarks int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_website_events WHERE website_id = $1`, siteResp.ID).Scan(&dbEvents); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_session_seq WHERE website_id = $1`, siteResp.ID).Scan(&dbSeqs); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_batch_watermark WHERE website_id = $1 AND commit_xid IS NOT NULL`, siteResp.ID).Scan(&dbWatermarks); err != nil {
		t.Fatal(err)
	}
	if dbEvents != 2 || dbSeqs != 1 || dbWatermarks != 1 {
		t.Fatalf("unexpected persisted counts: events=%d seqs=%d watermarks=%d", dbEvents, dbSeqs, dbWatermarks)
	}

	// 9. Refresh CAS 正常轮换（JSON 与 Host-Only HttpOnly Cookie 双路径）+ 重放旧 Refresh 令牌 -> 事务外撤销全会话 -> 原 Access 令牌即刻失效。
	refreshReqBody := fmt.Sprintf(`{"session_no":"%s","principal_id":"%s","role":"admin","refresh_token":"%s"}`,
		loginOut.SessionNo, adminID, loginOut.RefreshToken)
	rotRec := doJSON(e, http.MethodPost, "/v1/iam/authn/me/refresh", refreshReqBody, "")
	if rotRec.Code != http.StatusOK {
		t.Fatalf("first refresh CAS failed: code=%d body=%s", rotRec.Code, rotRec.Body.String())
	}
	var refreshCookie *http.Cookie
	for _, ck := range rotRec.Result().Cookies() {
		if ck.Name == "umami_refresh" {
			refreshCookie = ck
			if !ck.HttpOnly || ck.Domain != "" || ck.Path != "/v1/iam/authn/me" {
				t.Fatalf("unexpected umami_refresh cookie attributes: %+v", ck)
			}
		}
	}
	if refreshCookie == nil {
		t.Fatal("expected Host-Only HttpOnly umami_refresh cookie on refresh response")
	}
	cookieReq := httptest.NewRequest(http.MethodPost, "/v1/iam/authn/me/refresh", nil)
	cookieReq.AddCookie(refreshCookie)
	cookieReq.RemoteAddr = "198.51.100.77:54321"
	cookieRec := httptest.NewRecorder()
	e.ServeHTTP(cookieRec, cookieReq)
	if cookieRec.Code != http.StatusOK {
		t.Fatalf("cookie-based refresh CAS failed: code=%d body=%s", cookieRec.Code, cookieRec.Body.String())
	}
	// 重放已作废的 refresh 令牌。
	replayRec := doJSON(e, http.MethodPost, "/v1/iam/authn/me/refresh", refreshReqBody, "")
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on refresh replay, got %d body=%s", replayRec.Code, replayRec.Body.String())
	}
	// 原 access 令牌必须因会话已被即时撤销而立即被拒绝（证明无存活缓存）。
	afterReplay := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", loginOut.AccessToken)
	if afterReplay.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked access token to return 401 immediately, got %d", afterReplay.Code)
	}
	var replayAudits int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_auth_audit WHERE action = 'replay_detected' AND outcome = 'revoked'`).Scan(&replayAudits); err != nil {
		t.Fatal(err)
	}
	if replayAudits != 1 {
		t.Fatalf("expected 1 replay_detected audit row, got %d", replayAudits)
	}
}

func doJSON(h http.Handler, method, path, body, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.77:54321"
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func extractGooseUp(raw string) string {
	idx := strings.Index(raw, "-- +goose Down")
	if idx >= 0 {
		raw = raw[:idx]
	}
	return strings.ReplaceAll(raw, "-- +goose Up", "")
}
