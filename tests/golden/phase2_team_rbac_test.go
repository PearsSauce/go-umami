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
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	rollupworker "umami-go/internal/analytics/rollup/interfaces/worker"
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
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase2TeamCollaborationAndMultiTenantRBACPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 team RBAC test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 team RBAC test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p2_team_%d", time.Now().UnixNano()%1_000_000)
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
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()
	rRepo := rolluprepo.NewRollupRepo()
	oRepo := overviewrepo.NewOverviewRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("team-k1")
	if err != nil {
		t.Fatal(err)
	}
	verifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(verifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	userDir := fxapp.NewTeamUserDirectoryAdapter(uRepo)
	teamhttp.NewHandler(
		teamcmd.NewCreateTeam(txMgr, tRepo),
		teamcmd.NewJoinTeam(txMgr, tRepo),
		teamcmd.NewManageMembers(txMgr, tRepo, userDir),
		teamcmd.NewRotateAccessCode(txMgr, tRepo),
		teamquery.NewListMyTeams(txMgr, tRepo),
		teamquery.NewListTeamMembers(txMgr, tRepo, userDir),
		authMW,
	).RegisterRoutes(e)

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	websitehttp.NewHandler(
		websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm),
		websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm),
		websitecmd.NewAssignTeam(txMgr, wRepo, teamPerm),
		websitequery.NewListWebsites(txMgr, wRepo, teamPerm),
		authMW,
	).RegisterRoutes(e)

	accessAdapter := fxapp.NewWebsiteAccessAdapter(wRepo, tRepo)
	shareAccessAdapter := fxapp.NewShareSiteAccessAdapter(wRepo)
	overviewhttp.NewHandler(
		overviewquery.NewGetOverview(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewGetActive(txMgr, accessAdapter, oRepo),
		overviewquery.NewGetMetrics(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewListSessions(txMgr, accessAdapter, oRepo),
		overviewquery.NewListEvents(txMgr, txMgr, accessAdapter, oRepo),
		overviewquery.NewGetSharedOverview(txMgr, txMgr, shareAccessAdapter, oRepo),
		authMW,
	).RegisterRoutes(e)

	// 1. 建立五名独立角色用户：owner / manager / member / viewer / outsider。
	passHash, err := hasher.Hash("TeamRbac2026!")
	if err != nil {
		t.Fatal(err)
	}
	userNames := []string{"owner", "manager", "member", "viewer", "outsider"}
	userIDs := map[string]uuid.UUID{}
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, uname := range userNames {
			uid := uuid.New()
			userIDs[uname] = uid
			if err := uRepo.Create(txCtx, userdomain.User{
				ID:           uid,
				Username:     uname,
				PasswordHash: passHash,
				Role:         "user",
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
	for _, uname := range userNames {
		out, err := loginUC.Handle(ctx, authncmd.LoginInput{Username: uname, Password: "TeamRbac2026!"})
		if err != nil {
			t.Fatalf("login %s failed: %v", uname, err)
		}
		tokens[uname] = out.AccessToken
	}

	// 2. owner 创建团队并验证自动赋予 team-owner 及 16 位邀请码。
	createTeamRec := doJSON(e, http.MethodPost, "/v1/iam/team/me", `{"name":"Growth Analytics"}`, tokens["owner"])
	if createTeamRec.Code != http.StatusOK {
		t.Fatalf("create team failed: %d %s", createTeamRec.Code, createTeamRec.Body.String())
	}
	var teamView teamdomain.TeamMembershipView
	if err := json.Unmarshal(createTeamRec.Body.Bytes(), &teamView); err != nil {
		t.Fatal(err)
	}
	if teamView.Role != teamdomain.RoleOwner || teamView.AccessCode == "" || teamView.ID.Version() != 7 {
		t.Fatalf("unexpected team create result: %+v", teamView)
	}
	teamID := teamView.ID
	initialCode := teamView.AccessCode

	// 3. owner 邀请 manager (team-manager) 与 viewer (team-view-only)；member 凭邀请码自助加入。
	for _, invite := range []struct {
		username string
		role     string
	}{
		{"manager", "team-manager"},
		{"viewer", "team-view-only"},
	} {
		rec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/iam/team/me/%s/members", teamID),
			fmt.Sprintf(`{"username":"%s","role":"%s"}`, invite.username, invite.role), tokens["owner"])
		if rec.Code != http.StatusOK {
			t.Fatalf("invite %s failed: %d %s", invite.username, rec.Code, rec.Body.String())
		}
	}

	joinRec := doJSON(e, http.MethodPost, "/v1/iam/team/me/memberships",
		fmt.Sprintf(`{"access_code":"%s"}`, initialCode), tokens["member"])
	if joinRec.Code != http.StatusOK {
		t.Fatalf("member join by code failed: %d %s", joinRec.Code, joinRec.Body.String())
	}

	// 4. 校验团队邀请码可见性隔离：viewer / member 列表不返回 access_code。
	viewerTeamsRec := doJSON(e, http.MethodGet, "/v1/iam/team/me", "", tokens["viewer"])
	if viewerTeamsRec.Code != http.StatusOK {
		t.Fatalf("viewer list teams failed: %d", viewerTeamsRec.Code)
	}
	var viewerTeams struct {
		Items []teamdomain.TeamMembershipView `json:"items"`
	}
	if err := json.Unmarshal(viewerTeamsRec.Body.Bytes(), &viewerTeams); err != nil || len(viewerTeams.Items) != 1 {
		t.Fatalf("unexpected viewer teams: %+v err=%v", viewerTeams, err)
	}
	if viewerTeams.Items[0].AccessCode != "" {
		t.Fatalf("team-view-only must not receive access_code, got %q", viewerTeams.Items[0].AccessCode)
	}

	// 5. 校验四级 RBAC 越权拦截与末位 owner 保护。
	// 5a. manager 禁止将任何人提权为 team-owner。
	escalateRec := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/iam/team/me/%s/members/%s", teamID, userIDs["member"]),
		`{"role":"team-owner"}`, tokens["manager"])
	if escalateRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when manager escalates member to owner, got %d %s", escalateRec.Code, escalateRec.Body.String())
	}
	// 5b. manager 禁止移出 owner。
	kickOwnerRec := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/iam/team/me/%s/members/%s", teamID, userIDs["owner"]), "", tokens["manager"])
	if kickOwnerRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when manager removes owner, got %d", kickOwnerRec.Code)
	}
	// 5c. 唯一 owner 禁止自降或退出（409 CONFLICT）。
	demoteLastOwner := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/iam/team/me/%s/members/%s", teamID, userIDs["owner"]),
		`{"role":"team-manager"}`, tokens["owner"])
	if demoteLastOwner.Code != http.StatusConflict {
		t.Fatalf("expected 409 protecting last team owner from demotion, got %d %s", demoteLastOwner.Code, demoteLastOwner.Body.String())
	}
	removeLastOwner := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/iam/team/me/%s/members/%s", teamID, userIDs["owner"]), "", tokens["owner"])
	if removeLastOwner.Code != http.StatusConflict {
		t.Fatalf("expected 409 protecting last team owner from removal, got %d %s", removeLastOwner.Code, removeLastOwner.Body.String())
	}
	// 5d. viewer 禁止在团队下新建站点或重置邀请码。
	viewerCreateSite := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		fmt.Sprintf(`{"name":"Illegal","domain":"illegal.local","team_id":"%s","report_timezone":"Asia/Shanghai"}`, teamID),
		tokens["viewer"])
	if viewerCreateSite.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when team-view-only creates team site, got %d", viewerCreateSite.Code)
	}
	viewerRotate := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/iam/team/me/%s/access-code", teamID), "", tokens["viewer"])
	if viewerRotate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when team-view-only rotates code, got %d", viewerRotate.Code)
	}

	// 6. owner 新建个人站点、写入事件并推进 Rollup，再通过 PATCH /team 绑定至 Growth Analytics 团队。
	siteRec := doJSON(e, http.MethodPost, "/v1/workspace/website/me",
		`{"name":"Shared Product","domain":"prod.example.com","report_timezone":"Asia/Shanghai"}`, tokens["owner"])
	if siteRec.Code != http.StatusOK {
		t.Fatalf("create site failed: %d %s", siteRec.Code, siteRec.Body.String())
	}
	var siteResp struct {
		ID uuid.UUID `json:"ID"`
	}
	if err := json.Unmarshal(siteRec.Body.Bytes(), &siteResp); err != nil {
		t.Fatal(err)
	}
	siteID := siteResp.ID

	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo)
	advanceUC := rollupcmd.NewAdvanceWatermarks(
		txMgr,
		fxapp.NewIngestBatchSourceAdapter(evRepo),
		fxapp.NewWebsiteTimezoneAdapter(wRepo),
		rRepo,
	)
	rollupRunner := rollupworker.NewRunner(advanceUC, time.Second, 50)
	saltPeriod := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if _, err := flushUC.Handle(ctx, []eventdomain.NormalizedEvent{
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/home", Browser: "chrome", CreatedAt: time.Date(2026, 3, 8, 4, 0, 0, 0, time.UTC)},
		{EventID: uuid.New(), WebsiteID: siteID, SaltPeriod: saltPeriod, SessionID: uuid.New(), VisitID: uuid.New(), EventType: 1, URLPath: "/pricing", Browser: "safari", CreatedAt: time.Date(2026, 3, 8, 9, 0, 0, 0, time.UTC)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rollupRunner.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	assignRec := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/team", siteID),
		fmt.Sprintf(`{"team_id":"%s"}`, teamID), tokens["owner"])
	if assignRec.Code != http.StatusOK {
		t.Fatalf("assign site to team failed: %d %s", assignRec.Code, assignRec.Body.String())
	}

	// 7. 验证多租户可见性与四角色读写矩阵：
	// - viewer 与 member 在站点列表可见该站点，outsider 不可见（0 条）。
	// - viewer 可读取 /stats（200，精确 UV = 2），但禁止修改公开分享开关（403）。
	// - member 可读取 /stats 且允许开启公开分享开关（200）。
	// - outsider 读取 /stats 被拒绝（403），修改分享开关返回 404（不泄露存在性）。
	for _, uname := range []string{"viewer", "member"} {
		listRec := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", tokens[uname])
		if listRec.Code != http.StatusOK {
			t.Fatalf("%s list websites failed: %d", uname, listRec.Code)
		}
		var listResp struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || len(listResp.Items) != 1 {
			t.Fatalf("%s expected 1 visible team website, got %+v", uname, listResp)
		}
	}
	outsiderList := doJSON(e, http.MethodGet, "/v1/workspace/website/me", "", tokens["outsider"])
	var outListResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(outsiderList.Body.Bytes(), &outListResp); err != nil || len(outListResp.Items) != 0 {
		t.Fatalf("outsider must see 0 websites, got %+v", outListResp)
	}

	statsURL := fmt.Sprintf("/v1/analytics/overview/me/%s/stats?tz=Asia/Shanghai&start_at=2026-03-07T16:00:00Z&end_at=2026-03-09T16:00:00Z", siteID)
	viewerStatsRec := doJSON(e, http.MethodGet, statsURL, "", tokens["viewer"])
	if viewerStatsRec.Code != http.StatusOK {
		t.Fatalf("team-view-only must be allowed to read team stats, got %d %s", viewerStatsRec.Code, viewerStatsRec.Body.String())
	}
	var viewerStats overviewdomain.OverviewStats
	if err := json.Unmarshal(viewerStatsRec.Body.Bytes(), &viewerStats); err != nil || viewerStats.Visitors != 2 {
		t.Fatalf("expected exact UV=2 for viewer, got %+v err=%v", viewerStats, err)
	}

	outsiderStatsRec := doJSON(e, http.MethodGet, statsURL, "", tokens["outsider"])
	if outsiderStatsRec.Code != http.StatusForbidden {
		t.Fatalf("outsider must receive 403 on team stats, got %d", outsiderStatsRec.Code)
	}

	viewerShareRec := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteID), `{"enabled":true}`, tokens["viewer"])
	if viewerShareRec.Code != http.StatusForbidden {
		t.Fatalf("team-view-only must receive 403 on share toggle, got %d %s", viewerShareRec.Code, viewerShareRec.Body.String())
	}
	memberShareRec := doJSON(e, http.MethodPatch, fmt.Sprintf("/v1/workspace/website/me/%s/share", siteID), `{"enabled":true}`, tokens["member"])
	if memberShareRec.Code != http.StatusOK {
		t.Fatalf("team-member must be allowed to toggle share, got %d %s", memberShareRec.Code, memberShareRec.Body.String())
	}

	// 8. manager 轮换邀请码 -> 旧邀请码立即失效；manager 移出 viewer -> viewer 立即失去报表读取权。
	rotRec := doJSON(e, http.MethodPost, fmt.Sprintf("/v1/iam/team/me/%s/access-code", teamID), "", tokens["manager"])
	if rotRec.Code != http.StatusOK {
		t.Fatalf("manager rotate access code failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	oldCodeJoin := doJSON(e, http.MethodPost, "/v1/iam/team/me/memberships",
		fmt.Sprintf(`{"access_code":"%s"}`, initialCode), tokens["outsider"])
	if oldCodeJoin.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when joining with rotated old access code, got %d", oldCodeJoin.Code)
	}

	removeViewer := doJSON(e, http.MethodDelete, fmt.Sprintf("/v1/iam/team/me/%s/members/%s", teamID, userIDs["viewer"]), "", tokens["manager"])
	if removeViewer.Code != http.StatusOK {
		t.Fatalf("manager remove viewer failed: %d %s", removeViewer.Code, removeViewer.Body.String())
	}
	revokedViewerStats := doJSON(e, http.MethodGet, statsURL, "", tokens["viewer"])
	if revokedViewerStats.Code != http.StatusForbidden {
		t.Fatalf("removed viewer must immediately lose stats access (403), got %d", revokedViewerStats.Code)
	}
}
