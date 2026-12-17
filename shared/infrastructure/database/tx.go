package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrNoTx 表示仓储方法在未开启事务的上下文中被调用。
// 仓储必须经 MustTx 获取句柄，拿不到立即报错，绝不静默回落连接池（通则 §3.2）。
var ErrNoTx = errors.New("database: missing transaction in context")

// ErrReadOnlyTxUpgrade 表示在只读外层事务（RunReadTx / RunReplicaReadTx）中错误重入读写 RunTx。
// 防止静默复用只读事务引发隐蔽运行期 SQLSTATE 25006 错误。
var ErrReadOnlyTxUpgrade = errors.New("database: cannot upgrade read-only transaction to read-write")

// Executor 覆盖 sqlc 生成方法、动态分析查询与批刷 CopyFrom 所需的全部执行能力。
type Executor interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error)
}

// Transaction 表示绑定在请求上下文上的一条数据库事务。
type Transaction interface {
	Executor
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// TransactionManager 负责在主库上开启读写或只读事务。
type TransactionManager interface {
	Begin(ctx context.Context) (Transaction, error)
	BeginReadOnly(ctx context.Context) (Transaction, error)
}

// ReplicaTransactionManager 负责在只读副本上开启受超时保护的分析只读事务。
type ReplicaTransactionManager interface {
	BeginReplicaReadOnly(ctx context.Context) (Transaction, error)
}

type txContextKey struct{}

type txContextState struct {
	tx       Transaction
	readOnly bool
}

// WithTx 将事务句柄挂载到上下文中；事务句柄不得作为显式业务函数参数透传（通则 §3.2）。
func WithTx(ctx context.Context, tx Transaction) context.Context {
	return withTxState(ctx, tx, false)
}

func withTxState(ctx context.Context, tx Transaction, readOnly bool) context.Context {
	return context.WithValue(ctx, txContextKey{}, txContextState{tx: tx, readOnly: readOnly})
}

func txStateFromContext(ctx context.Context) (txContextState, bool) {
	st, ok := ctx.Value(txContextKey{}).(txContextState)
	return st, ok && st.tx != nil
}

// TxFromContext 从上下文读取当前已挂载的事务句柄。
func TxFromContext(ctx context.Context) (Transaction, bool) {
	st, ok := txStateFromContext(ctx)
	return st.tx, ok
}

// MustTx 是仓储层的唯一合法事务守卫。缺失事务直接返回 ErrNoTx。
func MustTx(ctx context.Context) (Transaction, error) {
	tx, ok := TxFromContext(ctx)
	if !ok {
		return nil, ErrNoTx
	}
	return tx, nil
}

// RunTx 在主库上开启读写事务并执行 fn；若外层 ctx 已携带读写事务则可重入复用，
// 若外层为只读事务则立即返回 ErrReadOnlyTxUpgrade 阻断静默误用（通则 §3.3）。
func RunTx(ctx context.Context, mgr TransactionManager, fn func(txCtx context.Context) error) error {
	if st, ok := txStateFromContext(ctx); ok {
		if st.readOnly {
			return ErrReadOnlyTxUpgrade
		}
		return fn(ctx)
	}
	tx, err := mgr.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	return executeTx(ctx, tx, false, fn)
}

// RunReadTx 在主库上开启只读事务并执行 fn；支持可重入复用外层读写或只读事务。
func RunReadTx(ctx context.Context, mgr TransactionManager, fn func(txCtx context.Context) error) error {
	if _, ok := txStateFromContext(ctx); ok {
		return fn(ctx)
	}
	tx, err := mgr.BeginReadOnly(ctx)
	if err != nil {
		return fmt.Errorf("begin read-only tx: %w", err)
	}
	return executeTx(ctx, tx, true, fn)
}

// RunReplicaReadTx 在只读副本上开启只读分析事务并执行 fn。
// 当副本因流复制恢复冲突取消查询（SQLSTATE 40001）时，自动退避重试 1 次（规范 §4.2）。
func RunReplicaReadTx(ctx context.Context, mgr ReplicaTransactionManager, fn func(txCtx context.Context) error) error {
	if _, ok := txStateFromContext(ctx); ok {
		return fn(ctx)
	}
	const maxAttempts = 2
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		tx, err := mgr.BeginReplicaReadOnly(ctx)
		if err != nil {
			return fmt.Errorf("begin replica read-only tx: %w", err)
		}
		lastErr = executeTx(ctx, tx, true, fn)
		if lastErr == nil || !isSerializationOrStandbyConflict(lastErr) || attempt+1 == maxAttempts {
			return lastErr
		}
		// 短暂退避避开副本冲突窗口，同时尊重调用方 ctx 取消。
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func executeTx(ctx context.Context, tx Transaction, readOnly bool, fn func(txCtx context.Context) error) error {
	txCtx := withTxState(ctx, tx, readOnly)
	committed := false
	defer func() {
		if !committed {
			// 提交前失败或 panic 必须回滚；若连接已关闭，回滚错误允许忽略（通则 §5.5）。
			_ = tx.Rollback(context.Background())
		}
	}()
	if err := fn(txCtx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

func isSerializationOrStandbyConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
}
