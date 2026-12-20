package database

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// AdvisoryLocker 抽象跨副本长流程（跨多条短事务）的 PostgreSQL 分布式互斥锁。
// 实现独占一条无事务连接持有 session 级 advisory lock，不产生 idle in transaction；
// 释放时若解锁失败强制销毁该连接，杜绝将持锁连接归还连接池。
type AdvisoryLocker interface {
	TryAcquire(ctx context.Context, lockKey string) (release func(), acquired bool, err error)
}

// TryAcquire 在主库连接池上申请一条独立无事务连接并尝试非阻塞获取 pg_try_advisory_lock。
func (m *PoolManager) TryAcquire(ctx context.Context, lockKey string) (func(), bool, error) {
	if m == nil || m.primary == nil {
		return nil, false, fmt.Errorf("database: primary pool unavailable for advisory lock")
	}
	conn, err := m.primary.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire advisory lock conn: %w", err)
	}
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext($1))", lockKey).Scan(&locked); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("try advisory lock %q: %w", lockKey, err)
	}
	if !locked {
		conn.Release()
		return nil, false, nil
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			uCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			var unlocked bool
			uErr := conn.QueryRow(uCtx, "SELECT pg_advisory_unlock(hashtext($1))", lockKey).Scan(&unlocked)
			cancel()
			if uErr != nil || !unlocked {
				// 解锁异常时主动销毁底层连接，确保 PostgreSQL 服务端立即释放会话锁且不污染连接池。
				_ = conn.Conn().Close(context.Background())
			}
			conn.Release()
		})
	}
	return release, true, nil
}
