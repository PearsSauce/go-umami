package cache

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ErrCacheDisabled 表示未启用外部共享缓存（如未配置 REDIS_URL），调用方应回落至进程内实现。
var ErrCacheDisabled = errors.New("cache: external redis store disabled")

// Store 定义跨实例共享短缓存与分布式原子限流基础设施契约。
// 约束（规范 §4.4 & §9.2）：
// 1. 所有调用必须在数据库事务外执行；
// 2. 严禁用于会话验票（IsActiveSessionFor）或 API Key 存活缓存。
type Store interface {
	Enabled() bool
	Ping(ctx context.Context) error
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
	DeleteByPrefix(ctx context.Context, prefix string) error
	AllowTokenBucket(ctx context.Context, key string, capacity, ratePerSec float64, cost int, now time.Time) (allowed bool, retryAfterSec int, err error)
	Close() error
}

// GetJSON 从共享缓存读取并反序列化指定类型；未命中或禁用时返回 found=false。
func GetJSON[T any](ctx context.Context, store Store, key string) (T, bool, error) {
	var zero T
	if store == nil || !store.Enabled() {
		return zero, false, nil
	}
	raw, hit, err := store.Get(ctx, key)
	if err != nil || !hit {
		return zero, false, err
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, false, err
	}
	return out, true, nil
}

// SetJSON 将指定值编码为 JSON 并按 TTL 写入共享缓存。
func SetJSON[T any](ctx context.Context, store Store, key string, value T, ttl time.Duration) error {
	if store == nil || !store.Enabled() {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return store.Set(ctx, key, raw, ttl)
}

// NoopStore 为未配置 REDIS_URL 时的零开销空实现，保障单机零依赖启动与离线单测。
type NoopStore struct{}

func NewNoopStore() *NoopStore {
	return &NoopStore{}
}

func (*NoopStore) Enabled() bool                                          { return false }
func (*NoopStore) Ping(context.Context) error                             { return ErrCacheDisabled }
func (*NoopStore) Get(context.Context, string) ([]byte, bool, error)      { return nil, false, nil }
func (*NoopStore) Set(context.Context, string, []byte, time.Duration) error { return nil }
func (*NoopStore) Delete(context.Context, ...string) error                { return nil }
func (*NoopStore) DeleteByPrefix(context.Context, string) error           { return nil }
func (*NoopStore) AllowTokenBucket(context.Context, string, float64, float64, int, time.Time) (bool, int, error) {
	return true, 0, ErrCacheDisabled
}
func (*NoopStore) Close() error { return nil }
