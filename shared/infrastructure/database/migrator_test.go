package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDuplicateEmbeddedMigration(t *testing.T) {
	for _, second := range []string{"b/001_users.sql", "001_other.sql", "01_users.sql"} {
		fsys := fstest.MapFS{
			"a/001_users.sql": {Data: []byte("SELECT 1")},
			second:            {Data: []byte("SELECT 2")},
		}
		if _, err := loadMigrations([]SeatMigrations{{Seat: "iam.user", FS: fsys}}); !errors.Is(err, ErrDuplicateMigrationVersion) {
			t.Errorf("second file %s: %v", second, err)
		}
	}
}

func newMigrationTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	if err := admin.Ping(ctx); err != nil {
		if os.Getenv("DATABASE_URL") == "" {
			t.Skip("local PostgreSQL not available")
		}
		t.Fatal(err)
	}
	schema := pgx.Identifier{fmt.Sprintf("migration_test_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg := admin.Config()
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "5s"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestMigrationHistoryPreflightPG18(t *testing.T) {
	ctx := t.Context()
	pool := newMigrationTestPool(t)
	early := fstest.MapFS{"001_a.sql": {Data: []byte("CREATE TABLE a(id INT)")}}
	late := fstest.MapFS{"001_b.sql": {Data: []byte("CREATE TABLE b(id INT)")}}
	seats := []SeatMigrations{{Seat: "early", FS: early}, {Seat: "late", FS: late}}
	check := func(want ...string) {
		t.Helper()
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			got, err := CheckMigrationHistory(ctx, tx, seats)
			if err == nil && !slices.Equal(got, want) {
				return fmt.Errorf("pending=%v, want %v", got, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check("early/001_a.sql", "late/001_b.sql")
	var absent bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NULL").Scan(&absent); err != nil || !absent {
		t.Fatalf("read-only preflight created schema_migrations: %v", err)
	}
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 2 {
		t.Fatalf("initialize: n=%d err=%v", n, err)
	}
	check()

	// 前一个座追加新版本，后一个座历史与打包内容不一致时不允许先提交前者。
	early["002_c.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE c AS SELECT current_setting('lock_timeout') AS timeout")}
	check("early/002_c.sql")
	original := late["001_b.sql"]
	late["001_b.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE b(id BIGINT)")}
	for _, tc := range []struct {
		manifest []SeatMigrations
		want     error
	}{
		{seats, ErrMigrationChecksumMismatch},
		{seats[:1], ErrUnknownMigrationVersion},
		{seats[1:], ErrMigrationChecksumMismatch},
	} {
		if _, err := CheckMigrationHistory(ctx, pool, tc.manifest); !errors.Is(err, tc.want) {
			t.Fatalf("preflight: got %v, want %v", err, tc.want)
		}
		if n, err := RunEmbeddedMigrations(ctx, pool, tc.manifest); !errors.Is(err, tc.want) || n != 0 {
			t.Fatalf("apply: n=%d err=%v, want %v", n, err, tc.want)
		}
		if err := pool.QueryRow(ctx, "SELECT to_regclass('c') IS NULL").Scan(&absent); err != nil || !absent {
			t.Fatalf("partial DDL before failure: %v", err)
		}
	}
	late["001_b.sql"] = original
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 1 {
		t.Fatalf("append migration: n=%d err=%v", n, err)
	}
	var local, session string
	if err := pool.QueryRow(ctx, "SELECT timeout, current_setting('lock_timeout') FROM c").Scan(&local, &session); err != nil || local != "2s" || session != "5s" {
		t.Fatalf("local=%s session=%s err=%v", local, session, err)
	}
	check()
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 0 {
		t.Fatalf("idempotent replay: n=%d err=%v", n, err)
	}
}

func TestMigrationLostHistoryPG18(t *testing.T) {
	ctx := t.Context()
	pool := newMigrationTestPool(t)
	seats := []SeatMigrations{{Seat: "iam.user", FS: fstest.MapFS{
		"001_base.sql":  {Data: []byte("CREATE TABLE iam_users(id INT)")},
		"002_extra.sql": {Data: []byte("CREATE TABLE extra(id INT)")},
		"003_final.sql": {Data: []byte("CREATE TABLE last_table(id INT)")},
	}}}
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); n != 3 || err != nil {
		t.Fatalf("initial run: applied=%d err=%v", n, err)
	}
	for _, damage := range []string{
		"DELETE FROM schema_migrations WHERE version='iam.user/002_extra.sql'",
		"TRUNCATE schema_migrations",
		"DROP TABLE schema_migrations",
	} {
		if _, err := pool.Exec(ctx, damage); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckMigrationHistory(ctx, pool, seats); !errors.Is(err, ErrIncompleteMigrationHistory) {
			t.Fatalf("preflight after %q: %v", damage, err)
		}
		if n, err := RunEmbeddedMigrations(ctx, pool, seats); n != 0 || !errors.Is(err, ErrIncompleteMigrationHistory) {
			t.Fatalf("run after %q: applied=%d err=%v", damage, n, err)
		}
	}
	var absent bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NULL").Scan(&absent); err != nil || !absent {
		t.Fatalf("lost migration history was recreated, err=%v", err)
	}
}

func TestMigrationRollbackAndUnlockPG18(t *testing.T) {
	ctx := t.Context()
	pool := newMigrationTestPool(t)
	// 独立连接用于确认迁移锁真正释放，避免同一后端进程的重入锁造成误判。
	observer, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Release()
	files := fstest.MapFS{
		"001_base.sql": {Data: []byte("CREATE TABLE base(id INT)")},
		"002_fail.sql": {Data: []byte("CREATE TABLE retry(id INT); SELECT 1/0")},
	}
	seats := []SeatMigrations{{Seat: "test", FS: files}}
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); n != 1 || err == nil {
		t.Fatalf("failure after first commit: n=%d err=%v", n, err)
	}
	pending, err := CheckMigrationHistory(ctx, observer, seats)
	if err != nil || !slices.Equal(pending, []string{"test/002_fail.sql"}) {
		t.Fatalf("pending %v: %v", pending, err)
	}

	files["002_fail.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE retry(id INT); SELECT pg_sleep(10)")}
	attempt, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	// 客户端截止时间与服务端 statement_timeout 均可先触发。
	var pgErr *pgconn.PgError
	if n, err := RunEmbeddedMigrations(attempt, pool, seats); n != 0 || err == nil ||
		(attempt.Err() == nil && (!errors.As(err, &pgErr) || pgErr.Code != "57014")) {
		t.Fatalf("expected cancellation: n=%d err=%v", n, err)
	}
	if _, err := observer.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", migrationLockKey); err != nil {
		t.Fatalf("migration lock still held: %v", err)
	}
	files["002_fail.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE retry(id INT)")}
	if n, err := RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 1 {
		t.Fatalf("retry after rollback: n=%d err=%v", n, err)
	}
}

func TestMigrationConcurrentStartupPG18(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool := newMigrationTestPool(t)
	seats := []SeatMigrations{{Seat: "test", FS: fstest.MapFS{
		"001_once.sql": {Data: []byte("SELECT pg_sleep(0.1); CREATE TABLE once_only(id INT)")},
	}}}
	type result struct {
		applied int
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			n, err := RunEmbeddedMigrations(ctx, pool, seats)
			results <- result{n, err}
		}()
	}
	total := 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Errorf("concurrent migration: %v", r.err)
		}
		total += r.applied
	}
	if total != 1 {
		t.Fatalf("expected a single application, got %d", total)
	}
}

func TestMigrationLockWaitCanceledPG18(t *testing.T) {
	pool := newMigrationTestPool(t)
	ctx := t.Context()
	err := withMigrationLock(ctx, pool, func(_ *pgxpool.Conn) error {
		wait, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		called := false
		err := withMigrationLock(wait, pool, func(_ *pgxpool.Conn) error {
			called = true
			return nil
		})
		if called || err == nil || wait.Err() == nil {
			t.Errorf("waiter entered critical section or did not respect deadline: called=%t err=%v", called, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := withMigrationLock(ctx, pool, func(_ *pgxpool.Conn) error { return nil }); err != nil {
		t.Fatalf("re-acquire after waiter timeout: %v", err)
	}
}
