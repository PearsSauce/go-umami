package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/infrastructure/cache"
)

const (
	defaultRatePerSec     = 50.0
	defaultBurst          = 150.0
	sweepThresholdBuckets = 4096
	sweepMinInterval      = 5 * time.Minute
	bucketIdleTTL         = 10 * time.Minute
)

type siteBucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// VitalsLimiter 实现按 website_id 隔离的 Core Web Vitals 限流器；
// 挂载 Redis 时走跨节点原子令牌桶，未配置或瞬断时透明回落有界本地内存令牌桶。
type VitalsLimiter struct {
	store      cache.Store
	ratePerSec float64
	burst      float64

	mu        sync.Mutex
	buckets   map[uuid.UUID]*siteBucket
	lastSweep time.Time
}

func NewVitalsLimiter(store cache.Store, ratePerSec, burst float64) *VitalsLimiter {
	if ratePerSec <= 0 {
		ratePerSec = defaultRatePerSec
	}
	if burst < 1 {
		burst = defaultBurst
	}
	return &VitalsLimiter{
		store:      store,
		ratePerSec: ratePerSec,
		burst:      burst,
		buckets:    make(map[uuid.UUID]*siteBucket),
	}
}

func (l *VitalsLimiter) Allow(websiteID uuid.UUID, cost int, now time.Time) (bool, int) {
	if l == nil || websiteID == uuid.Nil {
		return true, 0
	}
	if cost <= 0 {
		cost = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	if l.store != nil && l.store.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		allowed, retrySec, err := l.store.AllowTokenBucket(
			ctx,
			"rl:ingest:vitals:"+websiteID.String(),
			l.burst,
			l.ratePerSec,
			cost,
			now,
		)
		cancel()
		if err == nil {
			return allowed, retrySec
		}
	}

	need := float64(cost)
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
			tokens:     l.burst,
			lastRefill: now,
			lastSeen:   now,
		}
		l.buckets[websiteID] = b
	} else {
		if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
			b.tokens += elapsed * l.ratePerSec
			if b.tokens > l.burst {
				b.tokens = l.burst
			}
		}
		b.lastRefill = now
		b.lastSeen = now
	}

	if b.tokens >= need {
		b.tokens -= need
		return true, 0
	}
	deficit := need - b.tokens
	retrySec := int(math.Ceil(deficit / l.ratePerSec))
	if retrySec < 1 {
		retrySec = 1
	}
	return false, retrySec
}
