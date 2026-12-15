package golden_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	overviewhttp "umami-go/internal/analytics/overview/interfaces/http"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	teleratelimit "umami-go/internal/ingest/telemetry/infrastructure/ratelimit"
	healthhttp "umami-go/internal/platform/health/interfaces/http"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

func TestPhase4RedisSharedCacheInvalidationHealthAndTelemetryLimiterPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 redis integration test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 redis integration test (postgres unreachable): %v", err)
	}

	schema := fmt.Sprintf("p4_redis_%d", time.Now().UnixNano()%1_000_000)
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

	mr := miniredis.RunT(t)
	redisStore, err := cache.NewRedisStore("redis://"+mr.Addr()+"/0", "umami-p4")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = redisStore.Close() }()

	txMgr := database.NewPoolManager(pool, pool)
	uRepo := userrepo.NewUserRepo()
	tRepo := teamrepo.NewTeamRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	ovRepo := overviewrepo.NewOverviewRepo()

	// 1. 健康探针核验：Redis 在线返回 up；无 Redis 返回 disabled。
	e := fxapp.NewEcho(config.EnvConfig{})
	healthhttp.NewHandler().WithCacheStore(redisStore).RegisterRoutes(e)
	hRec := httptest.NewRecorder()
	e.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
	if hRec.Code != http.StatusOK {
		t.Fatalf("health expected 200, got %d", hRec.Code)
	}
	var hBody map[string]string
	_ = json.Unmarshal(hRec.Body.Bytes(), &hBody)
	if hBody["redis"] != "up" || hBody["database"] != "up" {
		t.Fatalf("expected redis=up database=up, got %+v", hBody)
	}

	// 2. 建立用户、站点与公开分享，验证站点校验与公开分享共享缓存命中与事务外主动失效。
	ownerID := idgen.MustNewV7()
	now := time.Now().UTC()
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		return uRepo.Create(txCtx, userdomain.User{
			ID:           ownerID,
			Username:     "redis_owner",
			PasswordHash: "$argon2id$stub",
			Role:         userdomain.RoleAdmin,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		t.Fatal(err)
	}

	lookupNodeA := fxapp.NewCachedWebsiteLookupAdapter(txMgr, wRepo, redisStore)
	lookupNodeB := fxapp.NewCachedWebsiteLookupAdapter(txMgr, wRepo, redisStore)
	invalidator := fxapp.NewWebsiteCacheInvalidatorAdapter(redisStore, lookupNodeA)
	teamPerm := fxapp.NewWebsiteTeamPermissionAdapter(tRepo)

	createSite := websitecmd.NewCreateWebsite(txMgr, wRepo, teamPerm)
	updateShare := websitecmd.NewUpdateShare(txMgr, wRepo, teamPerm).WithCacheInvalidator(invalidator)
	deleteSite := websitecmd.NewDeleteWebsite(txMgr, wRepo, teamPerm).WithCacheInvalidator(invalidator)

	site, err := createSite.Handle(ctx, websitecmd.CreateWebsiteInput{
		UserID: ownerID, Name: "Redis Cached Site", Domain: "cache.example.com", ReportTimezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	site, err = updateShare.Handle(ctx, websitecmd.UpdateShareInput{
		UserID: ownerID, WebsiteID: site.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 节点 A 触发 ExistsActive 填充 Redis，节点 B 立即命中共享缓存。
	if ok, err := lookupNodeA.ExistsActive(ctx, site.ID); err != nil || !ok {
		t.Fatalf("nodeA ExistsActive failed: ok=%v err=%v", ok, err)
	}
	if _, hit, _ := redisStore.Get(ctx, "site:active:"+site.ID.String()); !hit {
		t.Fatalf("expected site:active key written to redis")
	}
	if ok, err := lookupNodeB.ExistsActive(ctx, site.ID); err != nil || !ok {
		t.Fatalf("nodeB ExistsActive expected true from redis, got ok=%v err=%v", ok, err)
	}

	// 公开分享接口首次查询写入 Redis 30s 短缓存；关闭分享后事务外立即清理前缀缓存，后续立即返回 404。
	sharedUC := overviewquery.NewGetSharedOverview(txMgr, txMgr, fxapp.NewShareSiteAccessAdapter(wRepo), ovRepo).WithCacheStore(redisStore)
	noopMW := func(next echo.HandlerFunc) echo.HandlerFunc { return next }
	overviewhttp.NewHandler(nil, nil, nil, nil, nil, sharedUC, noopMW).RegisterRoutes(e)

	shareURL := fmt.Sprintf("/api/share/%s/overview?start_at=%s&end_at=%s",
		site.ShareID, now.Add(-24*time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	sRec1 := httptest.NewRecorder()
	e.ServeHTTP(sRec1, httptest.NewRequest(http.MethodGet, shareURL, nil))
	if sRec1.Code != http.StatusOK {
		t.Fatalf("first shared overview expected 200, got %d: %s", sRec1.Code, sRec1.Body.String())
	}
	// 关闭分享并触发事务外缓存失效。
	if _, err := updateShare.Handle(ctx, websitecmd.UpdateShareInput{
		UserID: ownerID, WebsiteID: site.ID, Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	sRec2 := httptest.NewRecorder()
	e.ServeHTTP(sRec2, httptest.NewRequest(http.MethodGet, shareURL, nil))
	if sRec2.Code != http.StatusNotFound {
		t.Fatalf("shared overview after disabling share expected immediate 404 via cache invalidation, got %d", sRec2.Code)
	}

	// 软删除站点后事务外同步清理 Redis 与本地 L1 缓存。
	if err := deleteSite.Handle(ctx, websitecmd.DeleteWebsiteInput{UserID: ownerID, WebsiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if _, hit, _ := redisStore.Get(ctx, "site:active:"+site.ID.String()); hit {
		t.Fatalf("expected site:active redis key deleted immediately after site soft delete")
	}
	if ok, err := lookupNodeA.ExistsActive(ctx, site.ID); err != nil || ok {
		t.Fatalf("nodeA ExistsActive after delete expected false, got ok=%v err=%v", ok, err)
	}

	// 3. 泳道 3 错误风暴限流跨实例共享验证。
	errLimA := teleratelimit.NewRedisErrorLimiter(redisStore, 0.001, 2)
	errLimB := teleratelimit.NewRedisErrorLimiter(redisStore, 0.001, 2)
	if !errLimA.Allow(site.ID, now) || !errLimB.Allow(site.ID, now) {
		t.Fatalf("first 2 telemetry error events across nodes expected allowed")
	}
	if errLimA.Allow(site.ID, now) {
		t.Fatalf("3rd telemetry error event expected rate-limited across nodes")
	}

	// 4. Redis 停机后健康探针汇报 down 但主服务仍存活。
	mr.Close()
	hRecDown := httptest.NewRecorder()
	e.ServeHTTP(hRecDown, httptest.NewRequest(http.MethodGet, "/v1/health/drain", nil))
	var hDownBody map[string]string
	_ = json.Unmarshal(hRecDown.Body.Bytes(), &hDownBody)
	if hRecDown.Code != http.StatusOK || hDownBody["redis"] != "down" {
		t.Fatalf("expected 200 with redis=down after redis stop, got %d %+v", hRecDown.Code, hDownBody)
	}
}
