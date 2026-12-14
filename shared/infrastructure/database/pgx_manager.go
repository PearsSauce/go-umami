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

func (m *PoolManager) BeginReplicaReadOnly(ctx context.Context) (Transaction, error) {
	tx, err := m.replica.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+m.replicaTimeout+"'"); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, fmt.Errorf("set replica statement_timeout: %w", err)
	}
	return tx, nil
}
