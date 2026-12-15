package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"

	eventdomain "umami-go/internal/ingest/event/domain"
	"umami-go/shared/infrastructure/cache"
)

const (
	sweepThresholdBuckets = 4096
	sweepMinInterval      = 5 * time.Minute
	bucketIdleTTL         = 10 * time.Minute
)

type siteBucket struct {
	tokens       float64
	lastCapacity float64
	lastRefill   time.Time
	lastSeen     time.Time
}

// TokenBucketLimiter 实现按 website_id 隔离的内存令牌桶限流器。
// 限流阈值经 RateLimitSource 实时读取，修改运行期配置后无需重启进程即刻生效。
type TokenBucketLimiter struct {
	source    eventdomain.RateLimitSource
	store     cache.Store
	mu        sync.Mutex
	buckets   map[uuid.UUID]*siteBucket
	lastSweep time.Time
}

// NewTokenBucketLimiter 构造单站点令牌桶限流器（默认进程内内存；挂载 Redis 后自动升级为跨节点原子限流）。
func NewTokenBucketLimiter(source eventdomain.RateLimitSource) *TokenBucketLimiter {
	return &TokenBucketLimiter{
		source:  source,
		buckets: make(map[uuid.UUID]*siteBucket),
	}
}

// WithCacheStore 挂载共享 Redis 缓存层；Redis 短暂异常时自动回落本地内存令牌桶，避免阻断采集。
func (l *TokenBucketLimiter) WithCacheStore(store cache.Store) *TokenBucketLimiter {
	l.store = store
	return l
}

// Allow 判定指定站点在当前时刻是否可消耗 cost 个事件配额；不足时返回建议重试秒数且不扣减余量。
func (l *TokenBucketLimiter) Allow(websiteID uuid.UUID, cost int, now time.Time) (bool, int) {
	if l == nil || l.source == nil || websiteID == uuid.Nil {
		return true, 0
	}
	limitPerMin := l.source.MaxEventsPerMinute()
	if limitPerMin <= 0 {
		return true, 0
	}
	if cost <= 0 {
		cost = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	capacity := float64(limitPerMin)
	ratePerSec := capacity / 60.0
	need := float64(cost)

	if l.store != nil && l.store.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		allowed, retrySec, err := l.store.AllowTokenBucket(
			ctx,
			"rl:ingest:site:"+websiteID.String(),
			capacity,
			ratePerSec,
			cost,
			now,
		)
		cancel()
		if err == nil {
			return allowed, retrySec
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) > sweepThresholdBuckets && (l.lastSweep.IsZero() || now.Sub(l.lastSweep) >= sweepMinInterval) {
		for id, b := range l.buckets {
			if now.Sub(b.lastSeen) > bucketIdleTTL {
				delete(l.buckets, id)
			}
		}
		l.lastSweep = now
	}

	b, ok := l.buckets[websiteID]
	if !ok {
		b = &siteBucket{
			tokens:       capacity,
			lastCapacity: capacity,
			lastRefill:   now,
			lastSeen:     now,
		}
		l.buckets[websiteID] = b
	} else {
		if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
			b.tokens += elapsed * ratePerSec
		}
		// 运行期调高阈值时立即释放新增配额，调低阈值时立即封顶，使管理员配置变更零延迟生效。
		if capacity > b.lastCapacity {
			b.tokens += capacity - b.lastCapacity
		}
		if b.tokens > capacity {
			b.tokens = capacity
		}
		b.lastCapacity = capacity
		b.lastRefill = now
		b.lastSeen = now
	}

	if b.tokens >= need {
		b.tokens -= need
		return true, 0
	}

	deficit := need - b.tokens
	retrySec := int(math.Ceil(deficit / ratePerSec))
	if retrySec < 1 {
		retrySec = 1
	}
	return false, retrySec
}
