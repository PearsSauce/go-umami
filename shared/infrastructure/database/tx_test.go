package database

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeTx struct {
	committed  bool
	rolledBack bool
}

func (f *fakeTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (f *fakeTx) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (f *fakeTx) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }
func (f *fakeTx) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, nil
}
func (f *fakeTx) Commit(context.Context) error   { f.committed = true; return nil }
func (f *fakeTx) Rollback(context.Context) error { f.rolledBack = true; return nil }

type fakeMgr struct {
	begins  int
	lastTx  *fakeTx
	readTxs int
}

func (m *fakeMgr) Begin(context.Context) (Transaction, error) {
	m.begins++
	m.lastTx = &fakeTx{}
	return m.lastTx, nil
}

func (m *fakeMgr) BeginReadOnly(context.Context) (Transaction, error) {
	m.readTxs++
	m.lastTx = &fakeTx{}
	return m.lastTx, nil
}

func (m *fakeMgr) BeginReplicaReadOnly(context.Context) (Transaction, error) {
	m.readTxs++
	m.lastTx = &fakeTx{}
	return m.lastTx, nil
}

func TestMustTxRejectsBareContext(t *testing.T) {
	if _, err := MustTx(context.Background()); !errors.Is(err, ErrNoTx) {
		t.Fatalf("expected ErrNoTx, got %v", err)
	}
}

func TestRunTxReentrantAndRollback(t *testing.T) {
	mgr := &fakeMgr{}
	err := RunTx(context.Background(), mgr, func(txCtx context.Context) error {
		if _, err := MustTx(txCtx); err != nil {
			t.Fatalf("expected active tx in outer RunTx: %v", err)
		}
		return RunTx(txCtx, mgr, func(innerCtx context.Context) error {
			if _, err := MustTx(innerCtx); err != nil {
				t.Fatalf("expected active tx in inner RunTx: %v", err)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mgr.begins != 1 {
		t.Fatalf("expected reentrant RunTx to open 1 tx, got %d", mgr.begins)
	}
	if !mgr.lastTx.committed || mgr.lastTx.rolledBack {
		t.Fatalf("expected committed=true rolledBack=false, got committed=%v rolledBack=%v", mgr.lastTx.committed, mgr.lastTx.rolledBack)
	}

	sentinel := errors.New("business failure")
	err = RunTx(context.Background(), mgr, func(txCtx context.Context) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
	if mgr.lastTx.committed || !mgr.lastTx.rolledBack {
		t.Fatalf("expected rollback on error")
	}
}

func TestRunReplicaReadTxRetriesOnceOn40001(t *testing.T) {
	mgr := &fakeMgr{}
	attempts := 0
	err := RunReplicaReadTx(context.Background(), mgr, func(txCtx context.Context) error {
		attempts++
		if attempts == 1 {
			return &pgconn.PgError{Code: "40001", Message: "canceling statement due to conflict with recovery"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if attempts != 2 || mgr.readTxs != 2 {
		t.Fatalf("expected 2 attempts and 2 replica txs, got attempts=%d readTxs=%d", attempts, mgr.readTxs)
	}
}

func TestRunTxRejectsReadOnlyUpgradeAndAllowsReadInsideWrite(t *testing.T) {
	mgr := &fakeMgr{}

	// 1. 只读外层事务内误调读写 RunTx 必须立即返回 ErrReadOnlyTxUpgrade 并回滚外层只读事务。
	err := RunReadTx(context.Background(), mgr, func(readCtx context.Context) error {
		return RunTx(readCtx, mgr, func(context.Context) error {
			return nil
		})
	})
	if !errors.Is(err, ErrReadOnlyTxUpgrade) {
		t.Fatalf("expected ErrReadOnlyTxUpgrade inside RunReadTx, got %v", err)
	}

	errReplica := RunReplicaReadTx(context.Background(), mgr, func(readCtx context.Context) error {
		return RunTx(readCtx, mgr, func(context.Context) error {
			return nil
		})
	})
	if !errors.Is(errReplica, ErrReadOnlyTxUpgrade) {
		t.Fatalf("expected ErrReadOnlyTxUpgrade inside RunReplicaReadTx, got %v", errReplica)
	}

	// 2. 读写外层事务内重入 RunReadTx 应合法复用外层读写事务。
	if err := RunTx(context.Background(), mgr, func(writeCtx context.Context) error {
		return RunReadTx(writeCtx, mgr, func(innerCtx context.Context) error {
			_, mErr := MustTx(innerCtx)
			return mErr
		})
	}); err != nil {
		t.Fatalf("expected RunReadTx inside RunTx to succeed, got %v", err)
	}
}
