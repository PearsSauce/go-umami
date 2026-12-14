package golden_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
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
	recordingcmd "umami-go/internal/ingest/recording/application/command"
	recordingdomain "umami-go/internal/ingest/recording/domain"
	recordingrepo "umami-go/internal/ingest/recording/infrastructure/repository"
	recordinghttp "umami-go/internal/ingest/recording/interfaces/http"
	recordingworker "umami-go/internal/ingest/recording/interfaces/worker"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/blobstore"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase3Lane2RecordingBlobStoreAndExperienceEndToEndPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 lane2 experience test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 lane2 experience test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p3_exp_%d", time.Now().UnixNano()%1_000_000)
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
	recRepo := recordingrepo.NewRecordingRepo()
	expRepo := exprepo.NewExperienceRepo()

	hasher := authncrypto.NewArgon2idHasher()
	signer, err := authncrypto.NewEphemeralES256Signer("exp-k1")
	if err != nil {
		t.Fatal(err)
	}
	jwtVerifier := authncrypto.NewVerifier(txMgr, signer, sRepo)
	authMW := fxapp.NewAuthMiddleware(jwtVerifier, nil)

	e := fxapp.NewEcho(config.EnvConfig{})
	loginUC := authncmd.NewLogin(txMgr, fxapp.NewUserCredentialAdapter(uRepo), sRepo, sRepo, hasher, signer)

	siteLookup := fxapp.NewWebsiteLookupAdapter(txMgr, wRepo)
	recFlusher := recordingcmd.NewFlushRecording(txMgr, recRepo, blobs)
	spool := recordingworker.NewSpool(recFlusher, time.Minute)
	recordinghttp.NewHandler(fxapp.NewRecordingWebsiteLookupAdapter(siteLookup), spool).RegisterRoutes(e)

	expAccess := fxapp.NewExperienceWebsiteAccessAdapter(wRepo, tRepo)
	exphttp.NewHandler(expquery.NewGetExperience(txMgr, txMgr, expAccess, expRepo, blobs), nil, authMW).RegisterRoutes(e)

	// 1. 建立 ownerA、viewerA（team-view-only）与 ownerB（独立租户）。
	passHash, err := hasher.Hash("ExpPass2026!")
	if err != nil {
		t.Fatal(err)
	}
	ownerAID, viewerAID, ownerBID := uuid.New(), uuid.New(), uuid.New()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		now := time.Now().UTC()
		for _, u := range []userdomain.User{
			{ID: ownerAID, Username: "exp_owner_a", PasswordHash: passHash, Role: "admin", CreatedAt: now, UpdatedAt: now},
			{ID: viewerAID, Username: "exp_viewer_a", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
			{ID: ownerBID, Username: "exp_owner_b", PasswordHash: passHash, Role: "user", CreatedAt: now, UpdatedAt: now},
		} {
			if err := uRepo.Create(txCtx, u); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	teamView, err := teamcmd.NewCreateTeam(txMgr, tRepo).Handle(ctx, teamcmd.CreateTeamInput{ActorID: ownerAID, Name: "UX Team"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := teamcmd.NewManageMembers(txMgr, tRepo, fxapp.NewTeamUserDirectoryAdapter(uRepo)).AddByUsername(ctx, teamcmd.AddMemberInput{
		ActorID: ownerAID, TeamID: teamView.ID, Username: "exp_viewer_a", Role: string(teamdomain.RoleViewOnly),
	}); err != nil {
		t.Fatal(err)
	}

	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)
	createSite := websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm)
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

	viewerATok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "exp_viewer_a", Password: "ExpPass2026!"})
	ownerBTok, _ := loginUC.Handle(ctx, authncmd.LoginInput{Username: "exp_owner_b", Password: "ExpPass2026!"})

	// 2. 验证 /api/record 1 MiB 请求体硬限。
	oversizeBody := fmt.Sprintf(`{"website":"%s","kind":"replay","events":"%s"}`, siteA.ID, strings.Repeat("x", recordingdomain.MaxRecordPayloadBytes+128))
	if rec := doJSON(e, http.MethodPost, "/api/record", oversizeBody, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >1 MiB /api/record payload, got %d", rec.Code)
	}

	// 3. 上报 siteA 两片录屏与 siteB 一片录屏 -> FlushOnce 异步打包至各自独立 .pack 对象（严禁跨站混包）。
	sessA := uuid.New()
	sessB := uuid.New()
	chunk0Raw := `[{"type":4,"timestamp":1000,"data":{"width":1280,"height":720}},{"type":2,"timestamp":1050,"data":{"node":{"type":0,"id":1}}}]`
	chunk1Raw := `[{"type":3,"timestamp":2100,"data":{"source":1,"positions":[{"x":12,"y":34}]}}]`

	for idx, raw := range []string{chunk0Raw, chunk1Raw} {
		body := fmt.Sprintf(`{"website":"%s","kind":"replay","session_id":"%s","chunk_index":%d,"url":"/pricing","started_at":%d,"ended_at":%d,"events":%s}`,
			siteA.ID, sessA, idx, 1000+idx*1000, 1500+idx*1000, raw)
		if rec := doJSON(e, http.MethodPost, "/api/record", body, ""); rec.Code != http.StatusOK {
			t.Fatalf("post siteA replay chunk %d failed: %d %s", idx, rec.Code, rec.Body.String())
		}
	}
	bodyB := fmt.Sprintf(`{"website":"%s","kind":"replay","session_id":"%s","chunk_index":0,"url":"/home","events":%s}`, siteB.ID, sessB, chunk0Raw)
	if rec := doJSON(e, http.MethodPost, "/api/record", bodyB, ""); rec.Code != http.StatusOK {
		t.Fatalf("post siteB replay chunk failed: %d %s", rec.Code, rec.Body.String())
	}

	if flushed, err := spool.FlushOnce(ctx); err != nil || flushed != 3 {
		t.Fatalf("spool flush replay failed: flushed=%d err=%v", flushed, err)
	}

	// 校验数据库对象键严格按 website_id 分离，且 siteA 两片共享同一个 .pack 的独立连续字节区间。
	var objA0, objA1, objB string
	var off0, len0, off1 int64
	if err := pool.QueryRow(ctx, `SELECT object_key, byte_offset, byte_length FROM ingest_replay_chunks WHERE website_id = $1 AND chunk_index = 0`, siteA.ID).Scan(&objA0, &off0, &len0); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT object_key, byte_offset FROM ingest_replay_chunks WHERE website_id = $1 AND chunk_index = 1`, siteA.ID).Scan(&objA1, &off1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT object_key FROM ingest_replay_chunks WHERE website_id = $1`, siteB.ID).Scan(&objB); err != nil {
		t.Fatal(err)
	}
	if objA0 != objA1 || off0 != 0 || off1 != len0 {
		t.Fatalf("expected siteA chunks packed contiguously in same .pack: obj0=%s obj1=%s off0=%d len0=%d off1=%d", objA0, objA1, off0, len0, off1)
	}
	if !strings.HasPrefix(objA0, "replays/raw/"+siteA.ID.String()+"/") || !strings.HasPrefix(objB, "replays/raw/"+siteB.ID.String()+"/") || objA0 == objB {
		t.Fatalf("per-site .pack isolation violated: objA=%s objB=%s", objA0, objB)
	}

	// 4. viewerA（team-view-only）读取清单并零解压 Range 透传两片分片，还原原文误差 = 0；ownerB 越权返回 403。
	chunksRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/replays/%s/chunks", siteA.ID, sessA), "", viewerATok.AccessToken)
	if chunksRec.Code != http.StatusOK || strings.Contains(chunksRec.Body.String(), "replays/raw/") {
		t.Fatalf("list chunks failed or leaked object_key: code=%d body=%s", chunksRec.Code, chunksRec.Body.String())
	}
	var chunksResp struct {
		Items []expdomain.ReplayChunkManifest `json:"items"`
	}
	if err := json.Unmarshal(chunksRec.Body.Bytes(), &chunksResp); err != nil || len(chunksResp.Items) != 2 {
		t.Fatalf("expected 2 chunk manifests, got %+v err=%v", chunksResp, err)
	}

	for i, want := range []string{chunk0Raw, chunk1Raw} {
		streamURL := fmt.Sprintf("/v1/analytics/experience/me/%s/replays/%s/chunks/%s/stream", siteA.ID, sessA, chunksResp.Items[i].ID)
		rec := doJSON(e, http.MethodGet, streamURL, "", viewerATok.AccessToken)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("stream chunk %d failed: code=%d ce=%q", i, rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "object-src 'none'") {
			t.Fatalf("missing strict CSP header on replay stream: %q", rec.Header().Get("Content-Security-Policy"))
		}
		gz, gErr := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if gErr != nil {
			t.Fatalf("gunzip chunk %d: %v", i, gErr)
		}
		plain, rErr := io.ReadAll(gz)
		_ = gz.Close()
		if rErr != nil || string(plain) != want {
			t.Fatalf("chunk %d content mismatch: got=%s want=%s err=%v", i, string(plain), want, rErr)
		}
		// 跨租户 ownerB 访问 siteA 录屏流必须 403。
		if forbid := doJSON(e, http.MethodGet, streamURL, "", ownerBTok.AccessToken); forbid.Code != http.StatusForbidden {
			t.Fatalf("cross-tenant replay stream expected 403, got %d", forbid.Code)
		}
	}

	// 5. 上报热图单帧快照与 3 条双策略点击坐标 -> FlushOnce -> 查询聚合与零脚本快照流。
	snapHTML := `<!doctype html><html><body><h1 id="title">Pricing</h1></body></html>`
	snapBody := fmt.Sprintf(`{"website":"%s","kind":"snapshot","snapshot":{"url":"/pricing","pageW":1280,"pageH":1400,"viewportW":1280,"viewportH":720,"html":%q}}`, siteA.ID, snapHTML)
	if rec := doJSON(e, http.MethodPost, "/api/record", snapBody, ""); rec.Code != http.StatusOK {
		t.Fatalf("post snapshot failed: %d %s", rec.Code, rec.Body.String())
	}
	clicksBody := fmt.Sprintf(`{"website":"%s","kind":"heatmap","events":[
		{"url":"/pricing","pageW":1280,"pageH":1400,"viewportW":1280,"viewportH":720,"rx":0.16,"ry":0.18,"selector":"#cta","elRelX":0.5,"elRelY":0.5},
		{"url":"/pricing","pageW":1280,"pageH":1400,"viewportW":1280,"viewportH":720,"rx":0.16,"ry":0.18,"selector":"#cta","elRelX":0.51,"elRelY":0.49},
		{"url":"/pricing","pageW":1280,"pageH":1400,"viewportW":1280,"viewportH":720,"rx":0.5,"ry":0.4,"selector":".card","elRelX":0.5,"elRelY":0.5}
	]}`, siteA.ID)
	if rec := doJSON(e, http.MethodPost, "/api/record", clicksBody, ""); rec.Code != http.StatusOK {
		t.Fatalf("post heatmap clicks failed: %d %s", rec.Code, rec.Body.String())
	}
	if flushed, err := spool.FlushOnce(ctx); err != nil || flushed != 4 {
		t.Fatalf("spool flush heatmap failed: flushed=%d err=%v", flushed, err)
	}

	hmRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/heatmaps?url_path=/pricing", siteA.ID), "", viewerATok.AccessToken)
	if hmRec.Code != http.StatusOK {
		t.Fatalf("get heatmap failed: %d %s", hmRec.Code, hmRec.Body.String())
	}
	var hmOut expdomain.HeatmapQueryResult
	if err := json.Unmarshal(hmRec.Body.Bytes(), &hmOut); err != nil {
		t.Fatal(err)
	}
	if hmOut.TotalClicks != 3 || hmOut.Snapshot == nil || hmOut.Snapshot.PageW != 1280 {
		t.Fatalf("unexpected heatmap query result: %+v", hmOut)
	}

	snapStreamRec := doJSON(e, http.MethodGet, fmt.Sprintf("/v1/analytics/experience/me/%s/heatmaps/snapshot?url_path=/pricing", siteA.ID), "", viewerATok.AccessToken)
	if snapStreamRec.Code != http.StatusOK || !strings.Contains(snapStreamRec.Header().Get("Content-Security-Policy"), "script-src 'none'") {
		t.Fatalf("get heatmap snapshot failed: code=%d csp=%q", snapStreamRec.Code, snapStreamRec.Header().Get("Content-Security-Policy"))
	}
	gzSnap, err := gzip.NewReader(bytes.NewReader(snapStreamRec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	plainSnap, err := io.ReadAll(gzSnap)
	_ = gzSnap.Close()
	if err != nil || string(plainSnap) != snapHTML {
		t.Fatalf("snapshot content mismatch: got=%q want=%q err=%v", string(plainSnap), snapHTML, err)
	}
}
