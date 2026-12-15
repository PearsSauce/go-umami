package cache

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultKeyPrefix   = "umami"
	defaultDialTimeout = 2 * time.Second
	defaultIOTimeout   = 300 * time.Millisecond
)

// tokenBucketLua 在 Redis 单线程原子执行令牌桶补充、动态阈值调节与扣减。
// 动态调高阈值时立即释放新增配额，调低阈值时立即封顶；拒绝时不扣减余量并返回精确 retry_after 秒数。
var tokenBucketLua = redis.NewScript(`
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local rate = tonumber(ARGV[2])
local cost = tonumber(ARGV[3])
local now_ms = tonumber(ARGV[4])
local ttl_ms = tonumber(ARGV[5])

local data = redis.call("HMGET", key, "tokens", "ts_ms", "cap")
local tokens = tonumber(data[1])
local ts_ms = tonumber(data[2])
local last_cap = tonumber(data[3])

if not tokens or not ts_ms then
	tokens = capacity
	ts_ms = now_ms
	last_cap = capacity
else
	local elapsed = (now_ms - ts_ms) / 1000.0
	if elapsed > 0 then
		tokens = tokens + elapsed * rate
	end
	if last_cap and capacity > last_cap then
		tokens = tokens + (capacity - last_cap)
	end
	if tokens > capacity then
		tokens = capacity
	end
	ts_ms = now_ms
end

local allowed = 0
local retry_sec = 0
if tokens >= cost then
	tokens = tokens - cost
	allowed = 1
else
	local deficit = cost - tokens
	retry_sec = math.ceil(deficit / rate)
	if retry_sec < 1 then
		retry_sec = 1
	end
end

redis.call("HSET", key, "tokens", tostring(tokens), "ts_ms", tostring(ts_ms), "cap", tostring(capacity))
redis.call("PEXPIRE", key, ttl_ms)
return {allowed, retry_sec}
`)

// RedisStore 基于 go-redis/v9 实现共享短缓存与跨节点原子令牌桶限流。
type RedisStore struct {
	client *redis.Client
	prefix string
}

// NewRedisStore 按 REDIS_URL（支持 redis:// 与 rediss://）初始化 Redis 客户端，严禁将含凭据的连接串写入日志。
func NewRedisStore(redisURL, keyPrefix string) (*RedisStore, error) {
	rawURL := strings.TrimSpace(redisURL)
	if rawURL == "" {
		return nil, ErrCacheDisabled
	}
	opts, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = defaultDialTimeout
	}
	if opts.ReadTimeout == 0 {
		opts.ReadTimeout = defaultIOTimeout
	}
	if opts.WriteTimeout == 0 {
		opts.WriteTimeout = defaultIOTimeout
	}
	if opts.PoolSize == 0 {
		opts.PoolSize = 32
	}
	if opts.MinIdleConns == 0 {
		opts.MinIdleConns = 4
	}
	opts.MaxRetries = 1

	pfx := strings.Trim(strings.TrimSpace(keyPrefix), ":")
	if pfx == "" {
		pfx = defaultKeyPrefix
	}
	return &RedisStore{
		client: redis.NewClient(opts),
		prefix: pfx + ":",
	}, nil
}

func (s *RedisStore) Enabled() bool {
	return s != nil && s.client != nil
}

func (s *RedisStore) fullKey(key string) string {
	return s.prefix + strings.TrimPrefix(key, s.prefix)
}

func (s *RedisStore) Ping(ctx context.Context) error {
	if !s.Enabled() {
		return ErrCacheDisabled
	}
	return s.client.Ping(ctx).Err()
}

func (s *RedisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if !s.Enabled() {
		return nil, false, nil
	}
	val, err := s.client.Get(ctx, s.fullKey(key)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return val, true, nil
}

func (s *RedisStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if !s.Enabled() {
		return nil
	}
	return s.client.Set(ctx, s.fullKey(key), value, ttl).Err()
}

func (s *RedisStore) Delete(ctx context.Context, keys ...string) error {
	if !s.Enabled() || len(keys) == 0 {
		return nil
	}
	full := make([]string, 0, len(keys))
	for _, k := range keys {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			full = append(full, s.fullKey(trimmed))
		}
	}
	if len(full) == 0 {
		return nil
	}
	return s.client.Unlink(ctx, full...).Err()
}

// DeleteByPrefix 使用非阻塞 SCAN + UNLINK 清理同前缀缓存键，严禁调用阻塞全库的 KEYS。
func (s *RedisStore) DeleteByPrefix(ctx context.Context, prefix string) error {
	if !s.Enabled() {
		return nil
	}
	pattern := s.fullKey(prefix) + "*"
	var cursor uint64
	for {
		keys, nextCursor, err := s.client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := s.client.Unlink(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return nil
}

func (s *RedisStore) AllowTokenBucket(
	ctx context.Context,
	key string,
	capacity, ratePerSec float64,
	cost int,
	now time.Time,
) (bool, int, error) {
	if !s.Enabled() {
		return true, 0, ErrCacheDisabled
	}
	if capacity <= 0 || ratePerSec <= 0 {
		return true, 0, nil
	}
	if cost <= 0 {
		cost = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	// 键过期时间设为满桶回充时长的 2 倍（至少 2 分钟），兼顾精度与闲置内存回收。
	fillSeconds := math.Ceil(capacity / ratePerSec)
	ttlMs := int64(math.Max(120, fillSeconds*2) * 1000)

	raw, err := tokenBucketLua.Run(
		ctx,
		s.client,
		[]string{s.fullKey(key)},
		capacity,
		ratePerSec,
		cost,
		now.UTC().UnixMilli(),
		ttlMs,
	).Slice()
	if err != nil {
		return false, 0, err
	}
	if len(raw) < 2 {
		return false, 0, fmt.Errorf("redis token bucket unexpected response length %d", len(raw))
	}
	allowedNum, ok1 := raw[0].(int64)
	retryNum, ok2 := raw[1].(int64)
	if !ok1 || !ok2 {
		return false, 0, fmt.Errorf("redis token bucket unexpected response types %T/%T", raw[0], raw[1])
	}
	return allowedNum == 1, int(retryNum), nil
}

func (s *RedisStore) Close() error {
	if !s.Enabled() {
		return nil
	}
	return s.client.Close()
}
