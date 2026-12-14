package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	expcmd "umami-go/internal/analytics/experience/application/command"
	expquery "umami-go/internal/analytics/experience/application/query"
	expdomain "umami-go/internal/analytics/experience/domain"
	exprepo "umami-go/internal/analytics/experience/infrastructure/repository"
	exphttp "umami-go/internal/analytics/experience/interfaces/http"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamcmd "umami-go/internal/iam/team/application/command"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	telehttp "umami-go/internal/ingest/telemetry/interfaces/http"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	vitalshttp "umami-go/internal/ingest/vitals/interfaces/http"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/blobstore"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase3Lane3TelemetryAndVitalsEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 telemetry/vitals test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 telemetry/vitals test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p3_tele_%d", time.Now().UnixNano()%1_000_000)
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

	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	teleRepo := telerepo.NewTelemetryRepo()
	vitRepo := vitalsrepo.NewVitalsRepo()
	expRepo := exprepo.NewExperienceRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("tele-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	siteLookup := fxapp.NewWebsiteLookupAdapter(txMgr, wRepo)

	// 配置可确定触发的站点令牌桶（burst=3, rate=1/s）验证泳道 3 内存限流防错误风暴。
	limiter := teledomain.NewTokenBucketLimiter(0.01, 3)
	teleSpool := teleworker.NewSpool(telecmd.NewFlushTelemetry(txMgr, teleRepo), time.Minute)
	telehttp.NewHandler(fxapp.NewTelemetryWebsiteLookupAdapter(siteLookup), limiter, teleSpool).RegisterRoutes(e)

	vitSpool := vitalsworker.NewSpool(vitalscmd.NewFlushVitals(txMgr, vitRepo), time.Minute)
	vitalshttp.NewHandler(fxapp.NewVitalsWebsiteLookupAdapter(siteLookup), vitSpool).RegisterRoutes(e)

	expAccess := fxapp.NewExperienceWebsiteAccessAdapter(wRepo, tRepo)
	expStatusWriter := fxapp.NewExperienceErrorIssueStatusAdapter(teleRepo)
	exphttp.NewHandler(
		expquery.NewGetExperience(txMgr, txMgr, expAccess, expRepo, blobs),
		expcmd.NewUpdateErrorIssue(txMgr, expAccess, expStatusWriter),
		authMW,
	).RegisterRoutes(e)

	// 1. 建立 ownerA、viewerA（team-view-only）与 ownerB（独立租户）。
	passHash, err := hasher.Hash("TelePass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerAID, viewerAID, ownerBID := uuid.New(), uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: ownerAID, Username: "tele_owner_a", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: viewerAID, Username: "tele_viewer_a", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
			{ID: ownerBID, Username: "tele_owner_b", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	teamView, err := teamcmd.NewCreateTeam(txMgr, tRepo).Handle(ctx, teamcmd.CreateTeamInput{ActorID: ownerAID, Name: "SRE Team"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := teamcmd.NewManageMembers(txMgr, tRepo, fxapp.NewTeamUserDirectoryAdapter(uRepo)).AddByUsername(ctx, teamcmd.AddMemberInput{
		ActorID: ownerAID, TeamID: teamView.ID, Username: "tele_viewer_a", Role: string(teamdomain.RoleViewOnly),
	}); err != nil {
		t.Fatal(err)
	}

	createSite := websitecmd.NewCreateWebsite(txMgr, wRepo, fxapp.NewWebsiteTeamPermissionAdapter(tRepo))
	siteA, err := createSite.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerAID, TeamID: &teamView.ID, Name: "Site A", Domain: "a.example.com", ReportTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	siteB, err := createSite.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerBID, Name: "Site B", Domain: "b.example.com", ReportTimezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}

	ownerATok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "tele_owner_a", Password: "TelePass2026!"})
	viewerATok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "tele_viewer_a", Password: "TelePass2026!"})
	ownerBTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "tele_owner_b", Password: "TelePass2026!"})

	// 2. 验证 /api/error 64 KiB 硬限。
	oversizeErr := fmt.Sprintf(`{"website":"%s","name":"Error","message":"%s"}`, siteA.ID, strings.Repeat("a", teledomain.MaxErrorPayloadBytes+100))
	if rec := doJSON(e, http.MethodPost, "/api/error", oversizeErr, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >64 KiB /api/error payload, got %d", rec.Code)
	}

	// 3. 上报 2 条构建哈希与动态 UUID 均不同的同源 TypeError -> 验证 RE2 指纹一致并聚类为 1 个 Issue（occurrences=2, affected_sessions=2）。
	sess1, sess2 := uuid.New(), uuid.New()
	errPayload1 := fmt.Sprintf(`{
		"website": "%s",
		"session_id": "%s",
		"url": "https://a.example.com/checkout?order=100123",
		"name": "TypeError",
		"message": "Cannot read 'amount' for user 550e8400-e29b-41d4-a716-446655440000",
		"stack": "TypeError: boom\n    at pay (https://cdn.example.com/app-a1b2c3d4.js?v=1:42:18)",
		"release": "web@3.5.1-rc1",
		"browser": "Chrome",
		"metadata": {"step": "card"}
	}`, siteA.ID, sess1)
	errPayload2 := fmt.Sprintf(`{
		"website": "%s",
		"session_id": "%s",
		"url": "/checkout?order=998877",
		"name": "TypeError",
		"message": "Cannot read 'amount' for user 123e4567-e89b-12d3-a456-426614174000",
		"stack": "TypeError: boom\n    at pay (https://cdn.example.com/app-deadbeef.js?v=2:99:31)",
		"release": "web@3.5.1-rc2",
		"browser": "Safari"
	}`, siteA.ID, sess2)

	rec1 := doJSON(e, http.MethodPost, "/api/error", errPayload1, "")
	if rec1.Code != http.StatusOK {
		t.Fatalf("post error 1 failed: %d %s", rec1.Code, rec1.Body.String())
	}
	rec2 := doJSON(e, http.MethodPost, "/api/error", errPayload2, "")
	if rec2.Code != http.StatusOK {
		t.Fatalf("post error 2 failed: %d %s", rec2.Code, rec2.Body.String())
	}
	var fp1, fp2 struct {
		Accepted    bool   `json:"accepted"`
		Fingerprint string `json:"fingerprint"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &fp1)
	_ = json.Unmarshal(rec2.Body.Bytes(), &fp2)
	if !fp1.Accepted || fp1.Fingerprint == "" || fp1.Fingerprint != fp2.Fingerprint {
		t.Fatalf("expected RE2 normalized fingerprint equality, got %q vs %q", fp1.Fingerprint, fp2.Fingerprint)
	}

	// 4. 消耗掉第 3 个令牌后，第 4 次对 siteA 立即触发 429 RATE_LIMITED，而 siteB 不受影响（独立桶）。
	if rec3 := doJSON(e, http.MethodPost, "/api/error", errPayload2, ""); rec3.Code != http.StatusOK {
		t.Fatalf("expected 3rd burst error to pass, got %d", rec3.Code)
	}
	if rec4 := doJSON(e, http.MethodPost, "/api/error", errPayload2, ""); rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 4th immediate error on siteA to return 429 RATE_LIMITED, got %d %s", rec4.Code, rec4.Body.String())
	}
	siteBErr := fmt.Sprintf(`{"website":"%s","name":"ReferenceError","message":"x is not defined"}`, siteB.ID)
	if recB := doJSON(e, http.MethodPost, "/api/error", siteBErr, ""); recB.Code != http.StatusOK {
		t.Fatalf("expected siteB independent token bucket to accept error, got %d", recB.Code)
	}

	flushedErrs, err := teleSpool.FlushOnce(ctx)
	if err != nil || flushedErrs != 4 {
		t.Fatalf("expected 4 flushed error events, got %d err=%v", flushedErrs, err)
	}

	// 5. viewerA 可读 siteA 错误聚合与样本，ownerB 跨租户被 403 拒收。
	listRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/errors", siteA.ID), "", viewerATok.AccessToken)
	if listRec.Code != http.StatusOK {
		t.Fatalf("viewerA list errors failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var issuesResp struct {
		Items []expdomain.ErrorIssueItem `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &issuesResp); err != nil {
		t.Fatal(err)
	}
	if len(issuesResp.Items) != 1 || issuesResp.Items[0].Occurrences != 3 || issuesResp.Items[0].AffectedSessions != 2 {
		t.Fatalf("expected 1 deduped issue with occurrences=3 affected_sessions=2, got %+v", issuesResp.Items)
	}
	issueID := issuesResp.Items[0].ID

	if crossRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/errors", siteA.ID), "", ownerBTok.AccessToken); crossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ownerB reading siteA errors, got %d", crossRec.Code)
	}

	evRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/errors/%s/events", siteA.ID, issueID), "", viewerATok.AccessToken)
	if evRec.Code != http.StatusOK {
		t.Fatalf("viewerA list error events failed: %d %s", evRec.Code, evRec.Body.String())
	}
	var evResp struct {
		Items []expdomain.ErrorEventItem `json:"items"`
	}
	_ = json.Unmarshal(evRec.Body.Bytes(), &evResp)
	if len(evResp.Items) != 3 {
		t.Fatalf("expected 3 raw error events for issue, got %d", len(evResp.Items))
	}

	// 6. 状态流转写权限校验：viewerA（只读）被 403 拒绝，ownerA 可标记 resolved。
	patchPath := fmt.Sprintf("/v1/analytics/experience/me/%s/errors/%s", siteA.ID, issueID)
	if rec := doJSON(e, http.MethodPatch, patchPath, `{"status":"resolved"}`, viewerATok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for view-only member updating error status, got %d", rec.Code)
	}
	patchRec := doJSON(e, http.MethodPatch, patchPath, `{"status":"resolved"}`, ownerATok.AccessToken)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("ownerA resolve issue failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var resolvedItem expdomain.ErrorIssueItem
	_ = json.Unmarshal(patchRec.Body.Bytes(), &resolvedItem)
	if resolvedItem.Status != "resolved" {
		t.Fatalf("expected status resolved, got %q", resolvedItem.Status)
	}

	// 7. 回归重开验证：已解决 Issue 再次写入相同指纹事件时自动恢复为 open 且 occurrences 累加为 4。
	reopenRec, err := teledomain.BuildErrorRecord(teledomain.ErrorInput{
		WebsiteID: siteA.ID,
		SessionID: uuid.New(),
		URLPath:   "/checkout",
		Name:      "TypeError",
		Message:   "Cannot read 'amount' for user 550e8400-e29b-41d4-a716-446655440000",
		Stack:     "TypeError: boom\n    at pay (https://cdn.example.com/app-ffffff00.js:12:4)",
		Release:   "web@3.5.2",
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	teleSpool.Enqueue(reopenRec)
	if _, err := teleSpool.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	recheckRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/errors?status=open", siteA.ID), "", ownerATok.AccessToken)
	var recheckResp struct {
		Items []expdomain.ErrorIssueItem `json:"items"`
	}
	_ = json.Unmarshal(recheckRec.Body.Bytes(), &recheckResp)
	if len(recheckResp.Items) != 1 || recheckResp.Items[0].Status != "open" || recheckResp.Items[0].Occurrences != 4 {
		t.Fatalf("expected resolved issue to auto-reopen with occurrences=4, got %+v", recheckResp.Items)
	}

	// 8. Core Web Vitals 批量上报（含非法指标拒收、服务端评级与精确 percentile_cont 分位数验证）。
	badVital := fmt.Sprintf(`{"website":"%s","metric":"UNKNOWN","value":120}`, siteA.ID)
	if rec := doJSON(e, http.MethodPost, "/api/vitals", badVital, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown CWV metric, got %d", rec.Code)
	}

	vitalsPayload := fmt.Sprintf(`{
		"website": "%s",
		"device": "desktop",
		"browser": "Chrome",
		"metrics": [
			{"url": "/pricing", "metric": "LCP", "value": 1000},
			{"url": "/pricing", "metric": "LCP", "value": 2000},
			{"url": "/pricing", "metric": "LCP", "value": 3000},
			{"url": "/docs",    "metric": "LCP", "value": 5000},
			{"url": "/pricing", "metric": "CLS", "value": 0.05},
			{"url": "/docs",    "metric": "INP", "value": 600}
		]
	}`, siteA.ID)
	if rec := doJSON(e, http.MethodPost, "/api/vitals", vitalsPayload, ""); rec.Code != http.StatusOK {
		t.Fatalf("post vitals failed: %d %s", rec.Code, rec.Body.String())
	}
	flushedVitals, err := vitSpool.FlushOnce(ctx)
	if err != nil || flushedVitals != 6 {
		t.Fatalf("expected 6 flushed vitals, got %d err=%v", flushedVitals, err)
	}

	vitRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/vitals", siteA.ID), "", viewerATok.AccessToken)
	if vitRec.Code != http.StatusOK {
		t.Fatalf("get vitals failed: %d %s", vitRec.Code, vitRec.Body.String())
	}
	var vitReport expdomain.VitalsReport
	if err := json.Unmarshal(vitRec.Body.Bytes(), &vitReport); err != nil {
		t.Fatal(err)
	}
	if vitReport.TotalSamples != 6 || len(vitReport.Metrics) != 3 || len(vitReport.Paths) != 2 {
		t.Fatalf("unexpected vitals report shape: %+v", vitReport)
	}
	// LCP 样本为 [1000, 2000, 3000, 5000] -> P50=2500, P75=3500 (needs-improvement), good=2/4=50.0%
	lcp := vitReport.Metrics[0]
	if lcp.MetricName != "LCP" || lcp.P50 != 2500 || lcp.P75 != 3500 || lcp.P75Rating != "needs-improvement" || lcp.GoodRate != 50 {
		t.Fatalf("unexpected exact LCP percentiles: %+v", lcp)
	}

	if crossVit := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/vitals", siteA.ID), "", ownerBTok.AccessToken); crossVit.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ownerB reading siteA vitals, got %d", crossVit.Code)
	}
}
