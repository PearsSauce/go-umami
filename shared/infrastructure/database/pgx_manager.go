package database

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PoolManager 封装 pgxpool.Pool，是全仓唯一允许调用 Begin 开启事务的位置（规范 §4.2）。
type PoolManager struct {
	primary        *pgxpool.Pool
	replica        *pgxpool.Pool
	replicaTimeout string
}

// NewPoolManager 构造主从事务管理器；若未配置独立只读副本则回落主库连接池。
func NewPoolManager(primary, replica *pgxpool.Pool) *PoolManager {
	if replica == nil {
		replica = primary
	}
	return &PoolManager{
		primary:        primary,
		replica:        replica,
		replicaTimeout: "30s",
	}
}

func (m *PoolManager) Begin(ctx context.Context) (Transaction, error) {
	return m.primary.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
}

func (m *PoolManager) BeginReadOnly(ctx context.Context) (Transaction, error) {
	return m.primary.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
}

type replicaSnapshotKey struct{}

// WithReplicaSnapshot 让下一次副本只读事务内的多条查询共用快照。已开启的外层事务沿用其隔离级别。
func WithReplicaSnapshot(ctx context.Context) context.Context {
	return context.WithValue(ctx, replicaSnapshotKey{}, true)
}

func (m *PoolManager) BeginReplicaReadOnly(ctx context.Context) (Transaction, error) {
	opts := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if snapshot, _ := ctx.Value(replicaSnapshotKey{}).(bool); snapshot {
		opts.IsoLevel = pgx.RepeatableRead
	}
	tx, err := m.replica.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+m.replicaTimeout+"'"); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, fmt.Errorf("set replica statement_timeout: %w", err)
	}
	return tx, nil
}
