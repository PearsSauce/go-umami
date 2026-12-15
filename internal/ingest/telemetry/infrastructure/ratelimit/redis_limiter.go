package ratelimit

import (
	"context"
	"time"

	"github.com/google/uuid"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	"umami-go/shared/infrastructure/cache"
)

// RedisErrorLimiter 基于共享 Redis Lua 令牌桶实现泳道 3 跨实例错误风暴限流，
// 未配置 Redis 或发生瞬断时透明回落本地内存令牌桶（规范 §9.2）。
type RedisErrorLimiter struct {
	store      cache.Store
	fallback   *teledomain.TokenBucketLimiter
	ratePerSec float64
	burst      float64
}

func NewRedisErrorLimiter(store cache.Store, ratePerSec, burst float64) *RedisErrorLimiter {
	if ratePerSec <= 0 {
		ratePerSec = 20
	}
	if burst < 1 {
		burst = 60
	}
	return &RedisErrorLimiter{
		store:      store,
		fallback:   teledomain.NewTokenBucketLimiter(ratePerSec, burst),
		ratePerSec: ratePerSec,
		burst:      burst,
	}
}

func (l *RedisErrorLimiter) Allow(websiteID uuid.UUID, now time.Time) bool {
	if l.store != nil && l.store.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		allowed, _, err := l.store.AllowTokenBucket(
			ctx,
			"rl:telemetry:error:"+websiteID.String(),
			l.burst,
			l.ratePerSec,
			1,
			now,
		)
		cancel()
		if err == nil {
			return allowed
		}
	}
	return l.fallback.Allow(websiteID, now)
}
