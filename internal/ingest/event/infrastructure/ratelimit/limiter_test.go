package ratelimit

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"

	"umami-go/shared/infrastructure/cache"
)

type atomicLimitSource struct {
	limit atomic.Int64
}

func (s *atomicLimitSource) MaxEventsPerMinute() int {
	return int(s.limit.Load())
}

func TestTokenBucketLimiter_QuotaRefillIsolationAndDynamicUpdate(t *testing.T) {
	src := &atomicLimitSource{}
	src.limit.Store(60) // 每秒补充 1 枚令牌

	limiter := NewTokenBucketLimiter(src)
	siteA := uuid.New()
	siteB := uuid.New()
	base := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)

	// 站点 A 消耗 50 枚后仍余 10 枚，批量请求 11 枚应被拒绝且不扣减余量。
	if ok, _ := limiter.Allow(siteA, 50, base); !ok {
		t.Fatalf("expected 50 events allowed within 60/min capacity")
	}
	ok, retrySec := limiter.Allow(siteA, 11, base)
	if ok || retrySec < 1 {
		t.Fatalf("expected batch of 11 denied with retryAfter >= 1, got ok=%v retry=%d", ok, retrySec)
	}
	// 余量 10 枚未被误扣，随后请求 10 枚应放行。
	if ok, _ := limiter.Allow(siteA, 10, base); !ok {
		t.Fatalf("expected remaining 10 events allowed")
	}
	if ok, retry := limiter.Allow(siteA, 1, base); ok || retry != 1 {
		t.Fatalf("expected 61st event denied with retry=1s, got ok=%v retry=%d", ok, retry)
	}

	// 站点 B 配额独立，不受站点 A 耗尽影响。
	if ok, _ := limiter.Allow(siteB, 5, base); !ok {
		t.Fatalf("expected site B unaffected by site A exhaustion")
	}

	// 推进 2 秒后站点 A 恢复 2 枚令牌。
	t2 := base.Add(2 * time.Second)
	if ok, _ := limiter.Allow(siteA, 2, t2); !ok {
		t.Fatalf("expected 2 refilled events after 2s")
	}
	if ok, _ := limiter.Allow(siteA, 1, t2); ok {
		t.Fatalf("expected 3rd event after 2s denied")
	}

	// 运行期动态调低阈值至 10/min，立即生效（站点 B 余量封顶为 10）。
	src.limit.Store(10)
	if ok, _ := limiter.Allow(siteB, 11, t2); ok {
		t.Fatalf("expected lowered runtime limit 10/min enforced immediately")
	}
	if ok, _ := limiter.Allow(siteB, 10, t2); !ok {
		t.Fatalf("expected exact 10 allowed under lowered limit")
	}

	// 运行期调高阈值至 30/min，同一时刻立即释放新增的 20 枚配额。
	src.limit.Store(30)
	if ok, _ := limiter.Allow(siteB, 20, t2); !ok {
		t.Fatalf("expected raised runtime limit to release +20 quota immediately")
	}
	if ok, _ := limiter.Allow(siteB, 1, t2); ok {
		t.Fatalf("expected 21st event after +20 raise denied")
	}
}

func TestTokenBucketLimiter_RedisSharedAcrossInstancesAndFallback(t *testing.T) {
	mr := miniredis.RunT(t)
	store, err := cache.NewRedisStore("redis://"+mr.Addr()+"/0", "umami-test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	src := &atomicLimitSource{}
	src.limit.Store(3)

	// 两个独立实例共享同一 Redis 配额。
	nodeA := NewTokenBucketLimiter(src).WithCacheStore(store)
	nodeB := NewTokenBucketLimiter(src).WithCacheStore(store)
	siteID := uuid.New()
	now := time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC)

	if ok, _ := nodeA.Allow(siteID, 2, now); !ok {
		t.Fatalf("nodeA expected 2 events allowed")
	}
	if ok, _ := nodeB.Allow(siteID, 1, now); !ok {
		t.Fatalf("nodeB expected remaining 1 event allowed")
	}
	if ok, retry := nodeA.Allow(siteID, 1, now); ok || retry < 1 {
		t.Fatalf("nodeA expected 4th cross-instance event denied, got ok=%v retry=%d", ok, retry)
	}

	// Redis 断开后自动平滑回落本地内存限流器，不阻断采集入口。
	mr.Close()
	if ok, _ := nodeA.Allow(siteID, 1, now); !ok {
		t.Fatalf("nodeA expected transparent local fallback after redis outage")
	}
}
