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
	teamcmd "umami-go/internal/iam/team/application/command"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	boardcmd "umami-go/internal/workspace/board/application/command"
	boardquery "umami-go/internal/workspace/board/application/query"
	boarddomain "umami-go/internal/workspace/board/domain"
	boardrepo "umami-go/internal/workspace/board/infrastructure/repository"
	boardhttp "umami-go/internal/workspace/board/interfaces/http"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkhttp "umami-go/internal/workspace/link/interfaces/http"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase3WorkspaceLinkAndBoardEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 link/board test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 link/board test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p3_ws_%d", time.Now().UnixNano()%1_000_000)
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
	lRepo := linkrepo.NewLinkRepo()
	bRepo := boardrepo.NewBoardRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("ws-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	linkPerm := fxapp.NewLinkWebsitePermissionAdapter(wRepo, tRepo)
	linkhttp.NewHandler(
		linkcmd.NewManageLinks(txMgr, linkPerm, lRepo),
		linkquery.NewListLinks(txMgr, linkPerm, lRepo),
		authMW,
	).RegisterRoutes(e)

	boardPerm := fxapp.NewBoardWebsitePermissionAdapter(wRepo, tRepo)
	boardhttp.NewHandler(
		boardcmd.NewManageBoards(txMgr, boardPerm, bRepo),
		boardquery.NewListBoards(txMgr, boardPerm, bRepo),
		authMW,
	).RegisterRoutes(e)

	// 1. 建立 ownerA、viewerA（team-view-only）与 ownerB（独立租户）。
	passHash, err := hasher.Hash("WsPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerAID, viewerAID, ownerBID := uuid.New(), uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: ownerAID, Username: "ws_owner_a", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: viewerAID, Username: "ws_viewer_a", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
			{ID: ownerBID, Username: "ws_owner_b", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	teamView, err := teamcmd.NewCreateTeam(txMgr, tRepo).Handle(ctx, teamcmd.CreateTeamInput{ActorID: ownerAID, Name: "Growth Team"})
	if err != nil {
		t.Fatal(err)
	}
	if teamView.ID.Version() != 7 {
		t.Fatalf("expected team ID to be UUID v7, got v%d (%s)", teamView.ID.Version(), teamView.ID)
	}
	addedMember, err := teamcmd.NewManageMembers(txMgr, tRepo, fxapp.NewTeamUserDirectoryAdapter(uRepo)).AddByUsername(ctx, teamcmd.AddMemberInput{
		ActorID: ownerAID, TeamID: teamView.ID, Username: "ws_viewer_a", Role: string(teamdomain.RoleViewOnly),
	})
	if err != nil {
		t.Fatal(err)
	}
	if addedMember.ID.Version() != 7 {
		t.Fatalf("expected team member ID to be UUID v7, got v%d (%s)", addedMember.ID.Version(), addedMember.ID)
	}

	siteA, err := websitecmd.NewCreateWebsite(txMgr, wRepo, fxapp.NewWebsiteTeamPermissionAdapter(tRepo)).Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerAID, TeamID: &teamView.ID, Name: "Site A", Domain: "a.example.com", ReportTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatal(err)
	}
	if siteA.ID.Version() != 7 {
		t.Fatalf("expected website ID to be UUID v7, got v%d (%s)", siteA.ID.Version(), siteA.ID)
	}

	ownerATok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ws_owner_a", Password: "WsPass2026!"})
	viewerATok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ws_viewer_a", Password: "WsPass2026!"})
	ownerBTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "ws_owner_b", Password: "WsPass2026!"})

	// 2. workspace.link：校验防开放重定向 XSS（javascript: 与协议相对路径均被 400 拒绝）。
	linkBase := fmt.Sprintf("/v1/workspace/link/me/%s", siteA.ID)
	if rec := doJSON(e, http.MethodPost, linkBase, `{"kind":"link","name":"XSS","slug":"bad1","target_url":"javascript:alert(1)"}`, ownerATok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: target_url, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodPost, linkBase, `{"kind":"link","name":"ProtoRel","slug":"bad2","target_url":"//evil.example.com"}`, ownerATok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for protocol-relative target_url, got %d", rec.Code)
	}

	// 3. 创建短链与像素，并验证短码冲突返回 409 CONFLICT。
	createLinkRec := doJSON(e, http.MethodPost, linkBase, `{"kind":"link","name":"春季发布","slug":"promo-2026","target_url":"https://umami.is/docs?utm=promo"}`, ownerATok.AccessToken)
	if createLinkRec.Code != http.StatusOK {
		t.Fatalf("create short link failed: %d %s", createLinkRec.Code, createLinkRec.Body.String())
	}
	var shortLink linkdomain.Link
	_ = json.Unmarshal(createLinkRec.Body.Bytes(), &shortLink)
	if shortLink.ID.Version() != 7 {
		t.Fatalf("expected short link ID to be UUID v7, got v%d (%s)", shortLink.ID.Version(), shortLink.ID)
	}

	if dupRec := doJSON(e, http.MethodPost, linkBase, `{"kind":"link","name":"重复短码","slug":"promo-2026","target_url":"https://umami.is/"}`, ownerATok.AccessToken); dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate slug, got %d", dupRec.Code)
	}

	createPixRec := doJSON(e, http.MethodPost, linkBase, `{"kind":"pixel","name":"邮件像素","slug":"mail-open"}`, ownerATok.AccessToken)
	if createPixRec.Code != http.StatusOK {
		t.Fatalf("create pixel failed: %d %s", createPixRec.Code, createPixRec.Body.String())
	}
	var pixel linkdomain.Link
	_ = json.Unmarshal(createPixRec.Body.Bytes(), &pixel)
	if pixel.ID.Version() != 7 {
		t.Fatalf("expected pixel ID to be UUID v7, got v%d (%s)", pixel.ID.Version(), pixel.ID)
	}

	// 4. 公开命中测试：/q/promo-2026 返回 302 + Location；/p/mail-open 返回 200 image/gif 43 字节。
	reqQ := httptest.NewRequest(http.MethodGet, "/q/promo-2026", nil)
	reqQ.Header.Set("Referer", "https://news.example.com/post/1")
	reqQ.Header.Set("User-Agent", "UmamiTestAgent/1.0")
	recQ := httptest.NewRecorder()
	e.ServeHTTP(recQ, reqQ)
	if recQ.Code != http.StatusFound || recQ.Header().Get("Location") != "https://umami.is/docs?utm=promo" {
		t.Fatalf("expected 302 redirect to target_url, got %d loc=%q", recQ.Code, recQ.Header().Get("Location"))
	}

	reqP := httptest.NewRequest(http.MethodGet, "/p/mail-open", nil)
	reqP.Header.Set("Referer", "https://mail.example.com/inbox")
	recP := httptest.NewRecorder()
	e.ServeHTTP(recP, reqP)
	if recP.Code != http.StatusOK || recP.Header().Get("Content-Type") != "image/gif" || !bytes.Equal(recP.Body.Bytes(), linkdomain.TransparentGIF1x1) {
		t.Fatalf("expected 200 43B transparent GIF, got %d ct=%q len=%d", recP.Code, recP.Header().Get("Content-Type"), recP.Body.Len())
	}

	// 5. 校验命中计数与留痕，以及 team-view-only 读写隔离与跨租户 403。
	hitsRec := doJSON(e, http.MethodGet, fmt.Sprintf("%s/%s/hits", linkBase, shortLink.ID), "", viewerATok.AccessToken)
	if hitsRec.Code != http.StatusOK {
		t.Fatalf("viewerA list hits failed: %d %s", hitsRec.Code, hitsRec.Body.String())
	}
	var hitsResp struct {
		Items []linkdomain.LinkHit `json:"items"`
	}
	_ = json.Unmarshal(hitsRec.Body.Bytes(), &hitsResp)
	if len(hitsResp.Items) != 1 || hitsResp.Items[0].ReferrerDomain != "news.example.com" || hitsResp.Items[0].ID.Version() != 7 {
		t.Fatalf("expected 1 UUID v7 hit with referrer news.example.com, got %+v", hitsResp.Items)
	}

	if rec := doJSON(e, http.MethodPost, linkBase, `{"kind":"pixel","name":"无权"}`, viewerATok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewerA creating link, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodGet, linkBase, "", ownerBTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ownerB listing siteA links, got %d", rec.Code)
	}

	// 停用短链后 /q/promo-2026 应立即返 404。
	if rec := doJSON(e, http.MethodPatch, fmt.Sprintf("%s/%s", linkBase, shortLink.ID), `{"enabled":false}`, ownerATok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("disable link failed: %d", rec.Code)
	}
	recQ2 := httptest.NewRecorder()
	e.ServeHTTP(recQ2, httptest.NewRequest(http.MethodGet, "/q/promo-2026", nil))
	if recQ2.Code != http.StatusNotFound {
		t.Fatalf("expected disabled short link to return 404, got %d", recQ2.Code)
	}
	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("%s/%s", linkBase, pixel.ID), "", ownerATok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("delete pixel failed: %d", rec.Code)
	}

	// 6. workspace.board：16 类组件目录校验、非法组件拒绝、CRUD 持久与 RBAC 隔离。
	boardBase := fmt.Sprintf("/v1/workspace/board/me/%s", siteA.ID)
	if rec := doJSON(e, http.MethodPost, boardBase, `{"name":"非法看板","widgets":[{"type":"not_allowed"}]}`, ownerATok.AccessToken); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unsupported widget type, got %d", rec.Code)
	}

	createBoardRec := doJSON(e, http.MethodPost, boardBase, `{
		"name": "高管增长看板",
		"description": "实时监测 UV 与 CWV",
		"widgets": [
			{"id":"w1","type":"kpi_stats","title":"核心 KPI","col_span":8,"row_span":1},
			{"id":"w2","type":"web_vitals","title":"性能分位","col_span":4,"row_span":1}
		]
	}`, ownerATok.AccessToken)
	if createBoardRec.Code != http.StatusOK {
		t.Fatalf("create board failed: %d %s", createBoardRec.Code, createBoardRec.Body.String())
	}
	var createdBoard boarddomain.Board
	_ = json.Unmarshal(createBoardRec.Body.Bytes(), &createdBoard)
	if createdBoard.ID.Version() != 7 {
		t.Fatalf("expected board ID to be UUID v7, got v%d (%s)", createdBoard.ID.Version(), createdBoard.ID)
	}
	if len(createdBoard.Widgets) != 2 {
		t.Fatalf("expected 2 widgets, got %d", len(createdBoard.Widgets))
	}

	patchBoardRec := doJSON(e, http.MethodPatch, fmt.Sprintf("%s/%s", boardBase, createdBoard.ID), `{
		"widgets": [
			{"id":"w2","type":"web_vitals","title":"性能分位","col_span":6,"row_span":1},
			{"id":"w3","type":"error_issues","title":"活跃错误","col_span":6,"row_span":1}
		]
	}`, ownerATok.AccessToken)
	if patchBoardRec.Code != http.StatusOK {
		t.Fatalf("patch board failed: %d %s", patchBoardRec.Code, patchBoardRec.Body.String())
	}

	listBoardRec := doJSON(e, http.MethodGet, boardBase, "", viewerATok.AccessToken)
	if listBoardRec.Code != http.StatusOK {
		t.Fatalf("viewerA list boards failed: %d", listBoardRec.Code)
	}
	var listBoardResp struct {
		Items   []boarddomain.Board          `json:"items"`
		Catalog []boarddomain.WidgetTypeSpec `json:"catalog"`
	}
	_ = json.Unmarshal(listBoardRec.Body.Bytes(), &listBoardResp)
	if len(listBoardResp.Catalog) != 16 || len(listBoardResp.Items) != 1 || listBoardResp.Items[0].Widgets[1].Type != "error_issues" {
		t.Fatalf("unexpected board list/catalog response: catalog=%d items=%+v", len(listBoardResp.Catalog), listBoardResp.Items)
	}

	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("%s/%s", boardBase, createdBoard.ID), "", viewerATok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewerA deleting board, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodGet, boardBase, "", ownerBTok.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ownerB reading siteA boards, got %d", rec.Code)
	}
	if rec := doJSON(e, http.MethodDelete, fmt.Sprintf("%s/%s", boardBase, createdBoard.ID), "", ownerATok.AccessToken); rec.Code != http.StatusOK {
		t.Fatalf("ownerA delete board failed: %d", rec.Code)
	}
}
