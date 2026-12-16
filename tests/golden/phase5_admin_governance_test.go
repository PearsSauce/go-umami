package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	expcmd "umami-go/internal/analytics/experience/application/command"
	expquery "umami-go/internal/analytics/experience/application/query"
	exprepo "umami-go/internal/analytics/experience/infrastructure/repository"
	exphttp "umami-go/internal/analytics/experience/interfaces/http"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
	apikeycmd "umami-go/internal/iam/apikey/application/command"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeyrepo "umami-go/internal/iam/apikey/infrastructure/repository"
	apikeyhttp "umami-go/internal/iam/apikey/interfaces/http"
	authncmd "umami-go/internal/iam/authn/application/command"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamcmd "umami-go/internal/iam/team/application/command"
	teamquery "umami-go/internal/iam/team/application/query"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	teamhttp "umami-go/internal/iam/team/interfaces/http"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	boardcmd "umami-go/internal/workspace/board/application/command"
	boardquery "umami-go/internal/workspace/board/application/query"
	boardrepo "umami-go/internal/workspace/board/infrastructure/repository"
	boardhttp "umami-go/internal/workspace/board/interfaces/http"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkhttp "umami-go/internal/workspace/link/interfaces/http"
	segmentcmd "umami-go/internal/workspace/segment/application/command"
	segmentquery "umami-go/internal/workspace/segment/application/query"
	segmentrepo "umami-go/internal/workspace/segment/infrastructure/repository"
	segmenthttp "umami-go/internal/workspace/segment/interfaces/http"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// TestPhase5AdminGovernanceBoundary2ATransferAndTeamDissolvePG18 在 PostgreSQL 18 上端到端验证：
// 1. 仅交互式平台管理员可访问 /v1/workspace/website/admin 与 /v1/iam/team/admin，普通用户与管理员 API Key 均返回 403。
// 2. 边界 2A：交互式平台管理员可只读巡检他人站点的概览/分群/短链/看板/体验数据，但写他人附属对象一律 403；管理员 API Key 读他人站点亦为 403。
// 3. 高危动作细化：team-member 禁止删除或重置团队站点（403），仅 owner/team-owner/team-manager/admin 允许。
// 4. 站点过户（PATCH /v1/workspace/website/admin/:id/transfer）强校验 X-Umami-Confirm，完整保留 Website ID 与历史 UV。
// 5. 团队解散（DELETE /v1/iam/team/{admin|me}/:team_id）强校验 X-Umami-Confirm，自动将团队内站点回退至创建者名下且不丢数据。
func TestPhase5AdminGovernanceBoundary2ATransferAndTeamDissolvePG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 admin governance test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 admin governance test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p5_gov_%d", time.Now().UnixNano()%1_000_000)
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
	tRepo := teamrepo.NewTeamRepo()
	sRepo := authnrepo.NewSessionRepo()
	kRepo := apikeyrepo.NewAPIKeyRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	teleRepo := telerepo.NewTelemetryRepo()
	vitRepo := vitalsrepo.NewVitalsRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()
	segRepo := segmentrepo.NewSegmentRepo()
	lRepo := linkrepo.NewLinkRepo()
	bRepo := boardrepo.NewBoardRepo()
	expRepo := exprepo.NewExperienceRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("gov-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	keyVerifier := apikeyquery.NewVerifyAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo))
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, keyVerifier)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	apikeyhttp.NewHandler(
		apikeycmd.NewCreateAPIKey(txMgr, kRepo, fxapp.NewAPIKeyUserStatusAdapter(uRepo)),
		apikeycmd.NewRevokeAPIKey(txMgr, kRepo),
		apikeyquery.NewListAPIKeys(txMgr, kRepo),
		authMW,
	).RegisterRoutes(e)

	userDir := fxapp.NewTeamUserDirectoryAdapter(uRepo)
	teamSitesPort := fxapp.NewTeamWebsitePortAdapter(wRepo, uRepo)
	teamhttp.NewHandler(
		teamcmd.NewCreateTeam(txMgr, tRepo),
		teamcmd.NewJoinTeam(txMgr, tRepo),
		teamcmd.NewManageMembers(txMgr, tRepo, userDir),
		teamcmd.NewRotateAccessCode(txMgr, tRepo),
		teamquery.NewListMyTeams(txMgr, tRepo).WithAdminPorts(userDir, teamSitesPort),
		teamquery.NewListTeamMembers(txMgr, tRepo, userDir).WithWebsites(teamSitesPort),
		authMW,
	).WithDeleteTeam(teamcmd.NewDeleteTeam(txMgr, tRepo, teamSitesPort)).RegisterRoutes(e)

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	ownerDir := fxapp.NewWebsiteOwnershipDirectoryAdapter(uRepo, tRepo)
	dataPurger := fxapp.NewWebsiteDataPurgerAdapter(evRepo, teleRepo, vitRepo, rRepo)
	websitehttp.NewHandler(
		websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm),
		websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm),
		websitequery.NewListWebsites(txMgr, wRepo, teamPerm).WithOwnershipDirectory(ownerDir),
		authMW,
	).
		WithReset(websitecmd.NewResetWebsite(txMgr, wRepo, teamPerm, dataPurger)).
		WithTransfer(websitecmd.NewTransferWebsite(txMgr, wRepo, ownerDir)).
		RegisterRoutes(e)

	ovAccess := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	overviewhttp.NewHandler(
		overviewquery.NewGetOverview(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewGetActive(txMgr, ovAccess, oRepo),
		overviewquery.NewGetMetrics(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewListSessions(txMgr, ovAccess, oRepo),
		overviewquery.NewListEvents(txMgr, txMgr, ovAccess, oRepo),
		overviewquery.NewGetSharedOverview(txMgr, txMgr, fxapp.NewShareSiteAccessAdapter(wRepo), oRepo),
		authMW,
	).RegisterRoutes(e)

	segAccess := fxapp.NewSegmentWebsitePermissionAdapter(wRepo, tRepo)
	segmenthttp.NewHandler(
		segmentcmd.NewManageSegments(txMgr, segAccess, segRepo),
		segmentquery.NewListSegments(txMgr, segAccess, segRepo),
		authMW,
	).RegisterRoutes(e)

	linkAccess := fxapp.NewLinkWebsitePermissionAdapter(wRepo, tRepo)
	linkhttp.NewHandler(
		linkcmd.NewManageLinks(txMgr, linkAccess, lRepo),
		linkquery.NewListLinks(txMgr, linkAccess, lRepo),
		authMW,
	).RegisterRoutes(e)

	boardAccess := fxapp.NewBoardWebsitePermissionAdapter(wRepo, tRepo)
	boardhttp.NewHandler(
		boardcmd.NewManageBoards(txMgr, boardAccess, bRepo),
		boardquery.NewListBoards(txMgr, boardAccess, bRepo),
		authMW,
	).RegisterRoutes(e)

	expAccess := fxapp.NewExperienceWebsiteAccessAdapter(wRepo, tRepo)
	exphttp.NewHandler(
		expquery.NewGetExperience(txMgr, txMgr, expAccess, expRepo),
		expcmd.NewUpdateErrorIssue(txMgr, expAccess, fxapp.NewExperienceErrorIssueStatusAdapter(teleRepo)),
		authMW,
	).RegisterRoutes(e)

	// 1. 创建 5 类账号：平台管理员 admin、普通用户 alice（团队所有者）、bob（团队成员）、carol（团队管理员）、dave（受让方）。
	passHash, err := hasher.Hash("GovPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	userSpecs := []struct {
		uname, display, email, role string
	}{
		{"gov_admin", "平台超管", "admin@gov.local", "admin"},
		{"alice", "爱丽丝", "alice@gov.local", "user"},
		{"bob", "鲍勃", "bob@gov.local", "user"},
		{"carol", "卡罗尔", "carol@gov.local", "user"},
		{"dave", "戴夫", "dave@gov.local", "user"},
	}
	userIDs := map[string]uuid.UUID{}
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, spec := range userSpecs {
			uid := uuid.New()
			userIDs[spec.uname] = uid
			if err := uRepo.Create(txCtx, userdomain.User{
				ID:           uid,
				Username:     spec.uname,
				DisplayName:  spec.display,
				Email:        spec.email,
				PasswordHash: passHash,
				Role:         spec.role,
				CreatedAt:    now,
				UpdatedAt:    now,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	tokens := map[string]string{}
	for _, spec := range userSpecs {
		out, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: spec.uname, Password: "GovPass2026!"})
		if err != nil {
			t.Fatalf("login %s failed: %v", spec.uname, err)
		}
		tokens[spec.uname] = out.AccessToken
	}

	// 为平台管理员签发一张 API Key，用于校验 API Key 不继承交互式管理员的跨租户巡检与治理特权。
	createKeyRec := doJSON(e, http.MethodPost, "/v1/iam/apikey/me", `{"name":"admin-automation-key","scopes":["analytics:read","websites:read","websites:write"]}`, tokens["gov_admin"])
	if createKeyRec.Code != http.StatusOK {
		t.Fatalf("create admin api key failed: %d %s", createKeyRec.Code, createKeyRec.Body.String())
	}
	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	if err := json.Unmarshal(createKeyRec.Body.Bytes(), &keyResp); err != nil || keyResp.RawKey == "" {
		t.Fatalf("parse admin api key failed: %s", createKeyRec.Body.String())
	}
	adminAPIKey := keyResp.RawKey
	if r := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", adminAPIKey); r.Code != http.StatusOK {
		t.Fatalf("admin API key must authenticate on /v1/workspace/website/me, got %d %s", r.Code, r.Body.String())
	}

	// 2. alice 建立团队并邀请 carol(team-manager) 与 bob(team-member)，创建个人站点与团队站点并写入 2 个独立访客事件。
	teamRec := doJSON(e, http.MethodPost, "/v1/iam/team/me", `{"name":"Alice 研发团队"}`, tokens["alice"])
	if teamRec.Code != http.StatusOK {
		t.Fatalf("alice create team failed: %d %s", teamRec.Code, teamRec.Body.String())
	}
	var team1 teamdomain.TeamMembershipView
	_ = json.Unmarshal(teamRec.Body.Bytes(), &team1)

	for _, inv := range []struct{ u, r string }{{"carol", "team-manager"}, {"bob", "team-member"}} {
		r := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/iam/team/me/%s/members", team1.ID),
			fmt.Sprintf(`{"username":"%s","role":"%s"}`, inv.u, inv.r), tokens["alice"])
		if r.Code != http.StatusOK {
			t.Fatalf("invite %s failed: %d %s", inv.u, r.Code, r.Body.String())
		}
	}

	teamSiteRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		fmt.Sprintf(`{"name":"Alice 团队主站","domain":"team.alice.local","team_id":"%s","report_timezone":"Asia/Shanghai"}`, team1.ID),
		tokens["alice"])
	if teamSiteRec.Code != http.StatusOK {
		t.Fatalf("create team site failed: %d %s", teamSiteRec.Code, teamSiteRec.Body.String())
	}
	var teamSite websitedomain.Website
	_ = json.Unmarshal(teamSiteRec.Body.Bytes(), &teamSite)

	personalSiteRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Alice 个人博客","domain":"blog.alice.local","report_timezone":"Asia/Shanghai"}`,
		tokens["alice"])
	if personalSiteRec.Code != http.StatusOK {
		t.Fatalf("create personal site failed: %d %s", personalSiteRec.Code, personalSiteRec.Body.String())
	}
	var personalSite websitedomain.Website
	_ = json.Unmarshal(personalSiteRec.Body.Bytes(), &personalSite)

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	advanceUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rRepo,
	)
	rollupRunner := rollupworker.NewRunner(advanceUC, time.Second, 50)
	saltPeriod := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	if _, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{
		{EventID: uuid.New(), WebsiteID: teamSite.ID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/t1", CreatedAt: time.Date(2026, 4, 5, 4, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: teamSite.ID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/t2", CreatedAt: time.Date(2026, 4, 5, 6, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: personalSite.ID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/p1", CreatedAt: time.Date(2026, 4, 5, 4, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: personalSite.ID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/p2", CreatedAt: time.Date(2026, 4, 5, 8, 0, 0, 0, time.UTC)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rollupRunner.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// 3. 校验管理面隔离：普通用户与管理员 API Key 访问 /admin 一律返回 403。
	for _, endpoint := range []string{"/v1/workspace/website/admin", "/v1/iam/team/admin"} {
		if r := doJSON(e, http.MethodGet, endpoint, "", tokens["alice"]); r.Code != http.StatusForbidden {
			t.Fatalf("non-admin must receive 403 on %s, got %d", endpoint, r.Code)
		}
		if r := doJSON(e, http.MethodGet, endpoint, "", adminAPIKey); r.Code != http.StatusForbidden {
			t.Fatalf("admin API key must receive 403 on %s, got %d %s", endpoint, r.Code, r.Body.String())
		}
	}

	// 4. 校验平台管理员全站站点台账与归属元数据，同时确认客户面 /me 不泄露他人邮箱。
	adminSitesRec := doJSON(e, http.MethodGet, "/v1/workspace/website/admin", "", tokens["gov_admin"])
	if adminSitesRec.Code != http.StatusOK {
		t.Fatalf("admin list all websites failed: %d %s", adminSitesRec.Code, adminSitesRec.Body.String())
	}
	var adminSitesResp struct {
		Items []websitedomain.Website `json:"items"`
		Total int64                   `json:"total"`
	}
	if err := json.Unmarshal(adminSitesRec.Body.Bytes(), &adminSitesResp); err != nil || adminSitesResp.Total != 2 || len(adminSitesResp.Items) != 2 {
		t.Fatalf("expected 2 hosted websites in admin catalog, got %+v err=%v", adminSitesResp, err)
	}
	foundTeamSiteMeta := false
	for _, item := range adminSitesResp.Items {
		if item.ID == teamSite.ID {
			foundTeamSiteMeta = true
			if item.OwnerUsername != "alice" || item.OwnerEmail != "alice@gov.local" || item.TeamName != "Alice 研发团队" {
				t.Fatalf("unexpected admin website ownership metadata: %+v", item)
			}
		}
	}
	if !foundTeamSiteMeta {
		t.Fatalf("team site missing from admin website list")
	}

	bobMeSitesRec := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", tokens["bob"])
	var bobMeSites struct {
		Items []websitedomain.Website `json:"items"`
	}
	_ = json.Unmarshal(bobMeSitesRec.Body.Bytes(), &bobMeSites)
	if len(bobMeSites.Items) != 1 || bobMeSites.Items[0].OwnerEmail != "" || bobMeSites.Items[0].TeamName != "Alice 研发团队" {
		t.Fatalf("client /me website list must include team_name but omit owner_email, got %+v", bobMeSites.Items)
	}

	// 5. 校验边界 2A：交互式 admin 只读巡检他人站点的概览/分群/短链/看板/体验（200），写他人附属对象一律 403；API Key 读他人站点亦 403。
	statsURL := fmt.Sprintf("/v1/analytics/overview/me/%s/stats?tz=Asia/Shanghai&start_at=2026-04-04T16:00:00Z&end_at=2026-04-06T16:00:00Z", personalSite.ID)
	adminStatsRec := doJSON(e, http.MethodGet, statsURL, "", tokens["gov_admin"])
	if adminStatsRec.Code != http.StatusOK {
		t.Fatalf("interactive admin must read foreign website stats, got %d %s", adminStatsRec.Code, adminStatsRec.Body.String())
	}
	var adminStats overviewdomain.OverviewStats
	if err := json.Unmarshal(adminStatsRec.Body.Bytes(), &adminStats); err != nil || adminStats.Visitors != 2 {
		t.Fatalf("expected exact UV=2 for admin inspect, got %+v err=%v", adminStats, err)
	}

	if r := doJSON(e, http.MethodGet, statsURL, "", adminAPIKey); r.Code != http.StatusForbidden {
		t.Fatalf("admin API key must NOT inherit cross-tenant read inspect, got %d", r.Code)
	}

	for _, readPath := range []string{
		fmt.Sprintf("/v1/workspace/segment/me/%s/segments", personalSite.ID),
		fmt.Sprintf("/v1/workspace/link/me/%s", personalSite.ID),
		fmt.Sprintf("/v1/workspace/board/me/%s", personalSite.ID),
		fmt.Sprintf("/v1/analytics/experience/me/%s/errors?start_at=2026-04-04T16:00:00Z&end_at=2026-04-06T16:00:00Z", personalSite.ID),
	} {
		if r := doJSON(e, http.MethodGet, readPath, "", tokens["gov_admin"]); r.Code != http.StatusOK {
			t.Fatalf("interactive admin read-only inspect expected 200 on %s, got %d %s", readPath, r.Code, r.Body.String())
		}
	}

	for _, writeCase := range []struct {
		method, path, body string
	}{
		{http.MethodPost, fmt.Sprintf("/v1/workspace/segment/me/%s/segments", personalSite.ID), `{"kind":"segment","name":"越权分群","parameters":{"filters":[{"column":"country","op":"eq","value":"CN"}]}}`},
		{http.MethodPost, fmt.Sprintf("/v1/workspace/link/me/%s", personalSite.ID), `{"kind":"pixel","name":"越权像素"}`},
		{http.MethodPost, fmt.Sprintf("/v1/workspace/board/me/%s", personalSite.ID), `{"name":"越权看板","widgets":[{"id":"w1","type":"kpi_stats","title":"KPI","col_span":6,"row_span":1}]}`},
		{http.MethodPatch, fmt.Sprintf("/v1/analytics/experience/me/%s/errors/%s", personalSite.ID, uuid.New()), `{"status":"resolved"}`},
	} {
		if r := doJSON(e, writeCase.method, writeCase.path, writeCase.body, tokens["gov_admin"]); r.Code != http.StatusForbidden {
			t.Fatalf("boundary 2A must forbid admin writing foreign resource %s %s, got %d %s", writeCase.method, writeCase.path, r.Code, r.Body.String())
		}
	}

	// 6. 校验高危权限细化：team-member(bob) 禁止删除或重置团队站点（403）。
	if r := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/workspace/website/me/%s", teamSite.ID), "", tokens["bob"]); r.Code != http.StatusForbidden {
		t.Fatalf("team-member must receive 403 when deleting team website, got %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/workspace/website/me/%s/reset", teamSite.ID), "", tokens["bob"]); r.Code != http.StatusForbidden {
		t.Fatalf("team-member must receive 403 when resetting team website, got %d %s", r.Code, r.Body.String())
	}

	// 7. 校验管理员站点过户：无确认头拒绝（400）；携确认头过户给 dave，保留 Website ID 与历史精确 UV=2。
	transferPath := fmt.Sprintf("/v1/workspace/website/admin/%s/transfer", personalSite.ID)
	transferBody := fmt.Sprintf(`{"user_id":"%s","team_id":null}`, userIDs["dave"])
	if r := doJSON(e, http.MethodPatch, transferPath, transferBody, tokens["gov_admin"]); r.Code != http.StatusBadRequest {
		t.Fatalf("transfer without X-Umami-Confirm must return 400, got %d", r.Code)
	}
	transferRec := doJSONWithHeaders(e, http.MethodPatch, transferPath, transferBody, tokens["gov_admin"], map[string]string{
		"X-Umami-Confirm": "workspace.website.write",
	})
	if transferRec.Code != http.StatusOK {
		t.Fatalf("admin transfer website failed: %d %s", transferRec.Code, transferRec.Body.String())
	}
	var transferred websitedomain.Website
	_ = json.Unmarshal(transferRec.Body.Bytes(), &transferred)
	if transferred.ID != personalSite.ID || transferred.UserID != userIDs["dave"] || transferred.TeamID != nil {
		t.Fatalf("unexpected transferred website: %+v", transferred)
	}
	if r := doJSON(e, http.MethodGet, statsURL, "", tokens["alice"]); r.Code != http.StatusForbidden {
		t.Fatalf("previous owner alice must lose access after transfer, got %d", r.Code)
	}
	daveStatsRec := doJSON(e, http.MethodGet, statsURL, "", tokens["dave"])
	if daveStatsRec.Code != http.StatusOK {
		t.Fatalf("new owner dave must gain access after transfer, got %d %s", daveStatsRec.Code, daveStatsRec.Body.String())
	}
	var daveStats overviewdomain.OverviewStats
	_ = json.Unmarshal(daveStatsRec.Body.Bytes(), &daveStats)
	if daveStats.Visitors != 2 {
		t.Fatalf("transferred site must keep exact UV=2, got %+v", daveStats)
	}

	// 8. 校验全站团队台账、团队成员与托管站点读取，以及团队解散（管理员与 team-owner 两条路径）。
	adminTeamsRec := doJSON(e, http.MethodGet, "/v1/iam/team/admin", "", tokens["gov_admin"])
	if adminTeamsRec.Code != http.StatusOK {
		t.Fatalf("admin list all teams failed: %d %s", adminTeamsRec.Code, adminTeamsRec.Body.String())
	}
	var adminTeamsResp struct {
		Items []teamdomain.TeamAdminView `json:"items"`
		Total int64                      `json:"total"`
	}
	_ = json.Unmarshal(adminTeamsRec.Body.Bytes(), &adminTeamsResp)
	if adminTeamsResp.Total != 1 || len(adminTeamsResp.Items) != 1 ||
		adminTeamsResp.Items[0].OwnerUsername != "alice" ||
		adminTeamsResp.Items[0].MemberCount != 3 ||
		adminTeamsResp.Items[0].WebsiteCount != 1 {
		t.Fatalf("unexpected admin teams catalog: %+v", adminTeamsResp)
	}

	adminTeamMembersRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/iam/team/admin/%s/members", team1.ID), "", tokens["gov_admin"])
	if adminTeamMembersRec.Code != http.StatusOK {
		t.Fatalf("admin list team members failed: %d %s", adminTeamMembersRec.Code, adminTeamMembersRec.Body.String())
	}
	var membersResp struct {
		Items []teamdomain.TeamMemberDetail `json:"items"`
	}
	_ = json.Unmarshal(adminTeamMembersRec.Body.Bytes(), &membersResp)
	if len(membersResp.Items) != 3 {
		t.Fatalf("expected 3 team members, got %d", len(membersResp.Items))
	}
	hasEmail := false
	for _, m := range membersResp.Items {
		if m.Username == "alice" && m.Email == "alice@gov.local" {
			hasEmail = true
		}
	}
	if !hasEmail {
		t.Fatalf("admin member listing must include member email, got %+v", membersResp.Items)
	}

	adminTeamSitesRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/iam/team/admin/%s/websites", team1.ID), "", tokens["gov_admin"])
	if adminTeamSitesRec.Code != http.StatusOK {
		t.Fatalf("admin list team websites failed: %d %s", adminTeamSitesRec.Code, adminTeamSitesRec.Body.String())
	}
	var teamSitesResp struct {
		Items []teamdomain.TeamWebsiteItem `json:"items"`
	}
	_ = json.Unmarshal(adminTeamSitesRec.Body.Bytes(), &teamSitesResp)
	if len(teamSitesResp.Items) != 1 || teamSitesResp.Items[0].ID != teamSite.ID {
		t.Fatalf("expected 1 hosted team site, got %+v", teamSitesResp.Items)
	}

	// team-manager(carol) 不可经客户面解散团队（403）。
	if r := doJSONWithHeaders(e, http.MethodDelete, fmt.Sprintf("/v1/iam/team/me/%s", team1.ID), "", tokens["carol"], map[string]string{
		"X-Umami-Confirm": "me.iam.team.write",
	}); r.Code != http.StatusForbidden {
		t.Fatalf("team-manager must receive 403 when dissolving team, got %d", r.Code)
	}

	// 管理员解散 team1：无确认头 400；携确认头 200 且回退 1 个站点，原团队站点仍存活于 alice 名下且 UV=2 完整保留。
	adminDissolvePath := fmt.Sprintf("/v1/iam/team/admin/%s", team1.ID)
	if r := doJSON(e, http.MethodDelete, adminDissolvePath, "", tokens["gov_admin"]); r.Code != http.StatusBadRequest {
		t.Fatalf("admin dissolve without confirm header must return 400, got %d", r.Code)
	}
	dissolveRec := doJSONWithHeaders(e, http.MethodDelete, adminDissolvePath, "", tokens["gov_admin"], map[string]string{
		"X-Umami-Confirm": "iam.team.write",
	})
	if dissolveRec.Code != http.StatusOK {
		t.Fatalf("admin dissolve team failed: %d %s", dissolveRec.Code, dissolveRec.Body.String())
	}
	var dissolveOut struct {
		DetachedWebsites int64 `json:"detached_websites"`
	}
	_ = json.Unmarshal(dissolveRec.Body.Bytes(), &dissolveOut)
	if dissolveOut.DetachedWebsites != 1 {
		t.Fatalf("expected detached_websites=1, got %+v", dissolveOut)
	}

	// 解散后原团队成员 bob 失去该站点访问权（403），而创建者 alice 仍保有该个人站点及 UV=2。
	teamStatsURL := fmt.Sprintf("/v1/analytics/overview/me/%s/stats?tz=Asia/Shanghai&start_at=2026-04-04T16:00:00Z&end_at=2026-04-06T16:00:00Z", teamSite.ID)
	if r := doJSON(e, http.MethodGet, teamStatsURL, "", tokens["bob"]); r.Code != http.StatusForbidden {
		t.Fatalf("former team member bob must lose access after team dissolution, got %d", r.Code)
	}
	aliceSurvivingStats := doJSON(e, http.MethodGet, teamStatsURL, "", tokens["alice"])
	if aliceSurvivingStats.Code != http.StatusOK {
		t.Fatalf("creator alice must retain detached website after dissolution, got %d %s", aliceSurvivingStats.Code, aliceSurvivingStats.Body.String())
	}
	var aliceStats overviewdomain.OverviewStats
	_ = json.Unmarshal(aliceSurvivingStats.Body.Bytes(), &aliceStats)
	if aliceStats.Visitors != 2 {
		t.Fatalf("detached website must preserve exact UV=2, got %+v", aliceStats)
	}

	// 验证 team-owner 可经客户面自行解散名下团队。
	team2Rec := doJSON(e, http.MethodPost, "/v1/iam/team/me", `{"name":"Alice 临时小组"}`, tokens["alice"])
	if team2Rec.Code != http.StatusOK {
		t.Fatalf("alice create second team failed: %d", team2Rec.Code)
	}
	var team2 teamdomain.TeamMembershipView
	_ = json.Unmarshal(team2Rec.Body.Bytes(), &team2)
	ownerDissolve := doJSONWithHeaders(e, http.MethodDelete, fmt.Sprintf("/v1/iam/team/me/%s", team2.ID), "", tokens["alice"], map[string]string{
		"X-Umami-Confirm": "me.iam.team.write",
	})
	if ownerDissolve.Code != http.StatusOK {
		t.Fatalf("team-owner dissolve own team failed: %d %s", ownerDissolve.Code, ownerDissolve.Body.String())
	}
}
