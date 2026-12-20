package golden_test

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	fxapp "umami-go/cmd/fx"
	authncmd "umami-go/internal/iam/authn/application/command"
	authnquery "umami-go/internal/iam/authn/application/query"
	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	healthhttp "umami-go/internal/platform/health/interfaces/http"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkhttp "umami-go/internal/workspace/link/interfaces/http"
	linkworker "umami-go/internal/workspace/link/interfaces/worker"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

type pgPoolHealthPinger struct {
	pingPrimary func(context.Context) error
	pingReplica func(context.Context) (bool, error)
}

func (p pgPoolHealthPinger) PingPrimary(ctx context.Context) error {
	return p.pingPrimary(ctx)
}

func (p pgPoolHealthPinger) PingReplica(ctx context.Context) (bool, error) {
	if p.pingReplica == nil {
		return false, nil
	}
	return p.pingReplica(ctx)
}

// TestP0PersistentES256SigningKeysRestartAndRotationPG18 实库验证：
// 1. 多副本并发冷启动在排他锁与单活跃唯一索引保护下收敛到同一持久化 ES256 密钥，且库中私钥为密文；
// 2. 新建签名器模拟进程重启后能直接验通重启前签发的访问令牌；
// 3. 错误主密钥拒绝启动并返回 ErrSigningKeyCorrupted；
// 4. 密钥轮换将旧密钥降为 verify_only 后，跨实例同时验通新旧 kid 令牌。
func TestP0PersistentES256SigningKeysRestartAndRotationPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_es256")
	defer cleanup()

	ctx := context.Background()
	sRepo := authnrepo.NewSessionRepo()
	masterKey := "prod-field-encryption-key-2026-high-entropy"

	newNode := func(key string) (*authncrypto.ES256Signer, *authncmd.EnsureActiveSigningKey) {
		cipher, err := authncrypto.NewSigningKeyCipher(key)
		if err != nil {
			t.Fatalf("new cipher: %v", err)
		}
		verifyQ := authnquery.NewGetVerifyPublicKey(txMgr, sRepo)
		signer := authncrypto.NewDeferredES256Signer(func(kid string) (*ecdsa.PublicKey, bool) {
			qCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return verifyQ.Handle(qCtx, kid)
		})
		ensureUC := authncmd.NewEnsureActiveSigningKey(txMgr, sRepo, cipher, signer)
		return signer, ensureUC
	}

	signerA, ensureA := newNode(masterKey)
	signerB, ensureB := newNode(masterKey)

	// 1. 两个副本并发冷启动，必须收敛到同一个活跃 kid。
	var wg sync.WaitGroup
	var kidA, kidB string
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		kidA, errA = ensureA.Handle(ctx)
	}()
	go func() {
		defer wg.Done()
		kidB, errB = ensureB.Handle(ctx)
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("concurrent signing key bootstrap failed: errA=%v errB=%v", errA, errB)
	}
	if kidA == "" || kidA != kidB {
		t.Fatalf("expected identical active kid across concurrent replicas, got kidA=%q kidB=%q", kidA, kidB)
	}

	// 验证库内仅存在 1 条 active 密钥，且私钥以密文存储而非明文 PEM。
	var activeCount int
	var privEnc string
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), MAX(private_key_enc) FROM iam_signing_keys WHERE status = 'active'`).Scan(&activeCount, &privEnc); err != nil {
		t.Fatal(err)
	}
	if activeCount != 1 || privEnc == "" || strings.Contains(privEnc, "PRIVATE KEY") {
		t.Fatalf("unexpected persisted signing key state: count=%d enc_len=%d", activeCount, len(privEnc))
	}

	// 2. 节点 A 签发令牌 -> 节点 B 与模拟重启后的节点 C 均能验通。
	now := time.Now().UTC()
	claims := authndomain.TokenClaims{
		SessionNo:   "sess-restart-01",
		PrincipalID: uuid.New(),
		ClientID:    "console",
		Role:        "admin",
		IssuedAt:    now.Unix(),
		ExpiresAt:   now.Add(15 * time.Minute).Unix(),
	}
	tokBeforeRestart, err := signerA.SignAccessToken(claims)
	if err != nil {
		t.Fatalf("sign token on node A: %v", err)
	}
	if got, err := signerB.VerifyAccessToken(tokBeforeRestart, now.Add(time.Minute)); err != nil || got.KID != kidA {
		t.Fatalf("node B failed to verify node A token: got=%+v err=%v", got, err)
	}

	signerC, ensureC := newNode(masterKey)
	kidC, err := ensureC.Handle(ctx)
	if err != nil || kidC != kidA {
		t.Fatalf("restarted node C expected kid=%q, got kid=%q err=%v", kidA, kidC, err)
	}
	if got, err := signerC.VerifyAccessToken(tokBeforeRestart, now.Add(time.Minute)); err != nil || got.SessionNo != claims.SessionNo {
		t.Fatalf("restarted node C failed to verify pre-restart token: got=%+v err=%v", got, err)
	}

	// 3. 错误主密钥必须快速失败，严禁静默生成不匹配临时密钥。
	_, ensureWrong := newNode("wrong-master-key-cannot-decrypt")
	if _, err := ensureWrong.Handle(ctx); !errors.Is(err, authndomain.ErrSigningKeyCorrupted) {
		t.Fatalf("expected ErrSigningKeyCorrupted under wrong FIELD_ENCRYPTION_KEY, got %v", err)
	}

	// 4. 节点 A 轮换密钥后，未重启的节点 C 通过 PublicKeyResolver 动态验通新 kid 令牌，且旧 kid 令牌仍可验通。
	kidNew, err := ensureA.Rotate(ctx, now.Add(2*time.Minute))
	if err != nil || kidNew == "" || kidNew == kidA {
		t.Fatalf("rotate signing key failed: new=%q old=%q err=%v", kidNew, kidA, err)
	}
	tokAfterRotate, err := signerA.SignAccessToken(claims)
	if err != nil {
		t.Fatalf("sign token after rotate: %v", err)
	}
	if got, err := signerC.VerifyAccessToken(tokAfterRotate, now.Add(3*time.Minute)); err != nil || got.KID != kidNew {
		t.Fatalf("node C failed to dynamically verify rotated kid %q: got=%+v err=%v", kidNew, got, err)
	}
	if got, err := signerA.VerifyAccessToken(tokBeforeRestart, now.Add(3*time.Minute)); err != nil || got.KID != kidA {
		t.Fatalf("node A failed to verify pre-rotation verify_only kid %q: got=%+v err=%v", kidA, got, err)
	}
}

// TestP0LinkHitSpoolBatchAggregationAndCacheInvalidationPG18 实库验证：
// 1. 公开短链 /q/:slug 与像素 /p/:slug 在异步 HitSpool + Redis 缓存模式下零写事务返回，停机排空后批量聚合计数与留痕准确无遗漏；
// 2. 停用短链提交后立即失效缓存，下一次访问即时返回 404；
// 3. 并发删链后缓冲队列中残留的失效 link_id 不会触发外键 23503 毒化同批正常链接落库。
func TestP0LinkHitSpoolBatchAggregationAndCacheInvalidationPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p0_link_spool")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	tRepo := teamrepo.NewTeamRepo()
	lRepo := linkrepo.NewLinkRepo()

	ownerID, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "link_spool_owner", "links.example.com", "UTC")

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	redisStore, err := cache.NewRedisStore("redis://"+mr.Addr()+"/0", "umami-p0-link")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = redisStore.Close() }()

	flushHits := linkcmd.NewFlushLinkHits(txMgr, lRepo)
	hitSpool := linkworker.NewHitSpool(flushHits, time.Hour)
	hitSpool.Start()

	perm := fxapp.NewLinkWebsitePermissionAdapter(wRepo, tRepo)
	manage := linkcmd.NewManageLinks(txMgr, perm, lRepo).
		WithCacheStore(redisStore).
		WithHitRecorder(hitSpool)

	e := fxapp.NewEcho(config.EnvConfig{})
	noopMW := func(next echo.HandlerFunc) echo.HandlerFunc { return next }
	linkhttp.NewHandler(manage, nil, noopMW).RegisterRoutes(e)

	shortLink, err := manage.HandleCreateLink(ctx, linkcmd.CreateLinkInput{
		ActorID:   ownerID,
		WebsiteID: siteID,
		Kind:      linkdomain.KindLink,
		Name:      "热点推广短链",
		Slug:      "burst-promo",
		TargetURL: "https://umami.is/features",
	})
	if err != nil {
		t.Fatal(err)
	}
	pixel, err := manage.HandleCreateLink(ctx, linkcmd.CreateLinkInput{
		ActorID:   ownerID,
		WebsiteID: siteID,
		Kind:      linkdomain.KindPixel,
		Name:      "群发邮件像素",
		Slug:      "burst-pixel",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 并发 50 次短链跳转 + 20 次像素加载，热路径全部走缓存 + 非阻塞 Spool。
	var wg sync.WaitGroup
	errCh := make(chan error, 70)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/q/burst-promo", nil)
			req.Header.Set("Referer", "https://newsletter.example.com/issue-1")
			req.Header.Set("User-Agent", "Mozilla/5.0 Chrome/130.0")
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://umami.is/features" {
				errCh <- errors.New("unexpected short link response")
			}
		}()
	}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/p/burst-pixel", nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errCh <- errors.New("unexpected pixel response")
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for reqErr := range errCh {
		t.Fatal(reqErr)
	}

	// 2. 停机排空后，数据库中的聚合计数与明细行数必须精确等于 50 与 20。
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := hitSpool.Stop(stopCtx); err != nil {
		t.Fatalf("hit spool stop failed: %v", err)
	}

	var linkCount, pixelCount, linkHitRows, pixelHitRows int64
	if err := pool.QueryRow(ctx, `SELECT hit_count FROM workspace_links WHERE id = $1`, shortLink.ID).Scan(&linkCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT hit_count FROM workspace_links WHERE id = $1`, pixel.ID).Scan(&pixelCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_link_hits WHERE link_id = $1`, shortLink.ID).Scan(&linkHitRows); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_link_hits WHERE link_id = $1`, pixel.ID).Scan(&pixelHitRows); err != nil {
		t.Fatal(err)
	}
	if linkCount != 50 || linkHitRows != 50 || pixelCount != 20 || pixelHitRows != 20 {
		t.Fatalf("expected 50/50 and 20/20 after spool drain, got link=%d/%d pixel=%d/%d", linkCount, linkHitRows, pixelCount, pixelHitRows)
	}

	// 3. 停用短链后事务外失效缓存，下一次 /q/burst-promo 必须立即返回 404。
	disabled := false
	if _, err := manage.HandleUpdateLink(ctx, linkcmd.UpdateLinkInput{
		ActorID:   ownerID,
		WebsiteID: siteID,
		LinkID:    shortLink.ID,
		Enabled:   &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	recDisabled := httptest.NewRecorder()
	e.ServeHTTP(recDisabled, httptest.NewRequest(http.MethodGet, "/q/burst-promo", nil))
	if recDisabled.Code != http.StatusNotFound {
		t.Fatalf("expected 404 immediately after disabling cached link, got %d", recDisabled.Code)
	}

	// 4. 混合包含已删除 link_id 与存活 pixel_id 的批次批刷时，自动跳过已删链接且不毒化正常写入。
	if err := manage.HandleDeleteLink(ctx, ownerID, siteID, shortLink.ID); err != nil {
		t.Fatal(err)
	}
	nWritten, err := flushHits.Handle(ctx, []linkdomain.LinkHit{
		{ID: uuid.New(), LinkID: shortLink.ID, WebsiteID: siteID, CreatedAt: time.Now().UTC()},
		{ID: uuid.New(), LinkID: pixel.ID, WebsiteID: siteID, CreatedAt: time.Now().UTC()},
	})
	if err != nil || nWritten != 1 {
		t.Fatalf("expected 1 surviving hit written without FK failure, got n=%d err=%v", nWritten, err)
	}
}

// TestP0RealHealthDrainWithPG18 实库验证 /v1/health/drain 真实主库探测、摘流 503 与主库失联 503。
func TestP0RealHealthDrainWithPG18(t *testing.T) {
	pool, _, cleanup := openP0TestSchema(t, "p0_health")
	defer cleanup()

	e := fxapp.NewEcho(config.EnvConfig{})
	h := healthhttp.NewHandler().WithDatabasePinger(pgPoolHealthPinger{
		pingPrimary: pool.Ping,
	})
	h.RegisterRoutes(e)

	// 1. 主库可达返回 200 ok。
	recOK := httptest.NewRecorder()
	e.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for healthy pg18 pool, got %d body=%s", recOK.Code, recOK.Body.String())
	}
	var bodyOK map[string]string
	_ = json.Unmarshal(recOK.Body.Bytes(), &bodyOK)
	if bodyOK["status"] != "ok" || bodyOK["database"] != "up" || bodyOK["replica"] != "disabled" {
		t.Fatalf("unexpected healthy payload: %+v", bodyOK)
	}

	// 2. 摘流置位后立即返回 503 draining。
	h.MarkDraining()
	recDrain := httptest.NewRecorder()
	e.ServeHTTP(recDrain, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
	if recDrain.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 while draining, got %d", recDrain.Code)
	}
	var bodyDrain map[string]string
	_ = json.Unmarshal(recDrain.Body.Bytes(), &bodyDrain)
	if bodyDrain["status"] != "draining" {
		t.Fatalf("unexpected draining payload: %+v", bodyDrain)
	}

	// 3. 主库连接池关闭后未摘流探针返回 503 degraded + database=down。
	eDown := fxapp.NewEcho(config.EnvConfig{})
	hDown := healthhttp.NewHandler().WithDatabasePinger(pgPoolHealthPinger{
		pingPrimary: pool.Ping,
	})
	hDown.RegisterRoutes(eDown)
	pool.Close()
	recDown := httptest.NewRecorder()
	eDown.ServeHTTP(recDown, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
	if recDown.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after closing primary pool, got %d body=%s", recDown.Code, recDown.Body.String())
	}
	var bodyDown map[string]string
	_ = json.Unmarshal(recDown.Body.Bytes(), &bodyDown)
	if bodyDown["status"] != "degraded" || bodyDown["database"] != "down" {
		t.Fatalf("unexpected degraded payload: %+v", bodyDown)
	}
}
