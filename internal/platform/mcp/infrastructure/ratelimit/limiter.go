package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/infrastructure/cache"
)

type localBucket struct {
	tokens float64
	last   time.Time
}

// Limiter 为 /mcp 端点提供按 API Key 隔离的令牌桶限流（优先 Redis 分布式原子桶，未接入时回落本地内存）。
// 所有方法均在数据库事务外执行（规范 §4.4）。
type Limiter struct {
	store      cache.Store
	ratePerMin int
	burst      float64

	mu      sync.Mutex
	buckets map[uuid.UUID]*localBucket
}

func NewLimiter(store cache.Store, ratePerMin int) *Limiter {
	if ratePerMin <= 0 {
		ratePerMin = 60
	}
	burst := math.Max(10, math.Min(30, float64(ratePerMin)/2))
	return &Limiter{
		store:      store,
		ratePerMin: ratePerMin,
		burst:      burst,
		buckets:    make(map[uuid.UUID]*localBucket),
	}
}

// Allow 判断指定主体（API Key 归属 ID 或 Key 标识）在当前时刻是否获得 1 个 MCP 调用令牌。
func (l *Limiter) Allow(ctx context.Context, subjectID uuid.UUID, now time.Time) (bool, int) {
	if l == nil || subjectID == uuid.Nil {
		return true, 0
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ratePerSec := float64(l.ratePerMin) / 60.0
	if l.store != nil && l.store.Enabled() {
		rCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		allowed, retryAfter, err := l.store.AllowTokenBucket(
			rCtx,
			"mcp:rl:"+subjectID.String(),
			l.burst,
			ratePerSec,
			1,
			now,
		)
		cancel()
		if err == nil {
			return allowed, retryAfter
		}
	}
	return l.allowLocal(subjectID, ratePerSec, now)
}

func (l *Limiter) allowLocal(subjectID uuid.UUID, ratePerSec float64, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) > 4096 {
		cutoff := now.Add(-15 * time.Minute)
		for id, b := range l.buckets {
			if b.last.Before(cutoff) {
				delete(l.buckets, id)
			}
		}
	}

	b, ok := l.buckets[subjectID]
	if !ok {
		b = &localBucket{tokens: l.burst, last: now}
		l.buckets[subjectID] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(l.burst, b.tokens+elapsed*ratePerSec)
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens -= 1
		return true, 0
	}
	waitSec := int(math.Ceil((1 - b.tokens) / ratePerSec))
	if waitSec < 1 {
		waitSec = 1
	}
	return false, waitSec
}
