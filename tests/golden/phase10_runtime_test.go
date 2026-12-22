package golden_test

import (
	"context"
	"errors"
	"testing"

	fxapp "umami-go/cmd/fx"
	healthdomain "umami-go/internal/platform/health/domain"
	healthrepo "umami-go/internal/platform/health/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

func TestPhase10RuntimePG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	var plain bool
	if err := f.pool.QueryRow(t.Context(), "SELECT NOT EXISTS (SELECT FROM pg_extension WHERE extname='timescaledb')").Scan(&plain); err != nil || !plain {
		t.Fatalf("expected ordinary PostgreSQL: %v", err)
	}
	checkRuntimeBacklog(t, f)
}

func TestPhase10TimescaleRuntimePG18(t *testing.T) {
	pool := openTimescaleTestSchema(t)
	report, _, err := database.PrepareDatabase(t.Context(), pool, fxapp.OrderedSeatMigrations(), true)
	if err != nil || report.Status != database.UpgradeReady {
		t.Fatalf("TimescaleDB runtime setup: %+v err=%v", report, err)
	}
	var jobs int
	if err := pool.QueryRow(t.Context(), `
		SELECT count(*) FROM timescaledb_information.jobs
		WHERE hypertable_schema=current_schema() AND proc_name='policy_compression' AND scheduled`).Scan(&jobs); err != nil || jobs != 3 {
		t.Fatalf("expected three scheduled compression jobs, got %d err=%v", jobs, err)
	}
	checkRuntimeBacklog(t, historyFixtureWithPool(t, pool, database.NewPoolManager(pool, nil), "UTC"))
}

func checkRuntimeBacklog(t *testing.T, f *historyFixture) {
	t.Helper()
	ctx := t.Context()
	repo := &healthrepo.Runtime{}
	if _, _, err := repo.Backlog(ctx); !errors.Is(err, database.ErrNoTx) {
		t.Fatalf("unguarded backlog read: %v", err)
	}
	if _, err := repo.ReplicaLag(ctx, "0/0"); !errors.Is(err, database.ErrNoTx) {
		t.Fatalf("unguarded replica read: %v", err)
	}
	read := func() healthdomain.Backlog {
		t.Helper()
		var b healthdomain.Backlog
		var lsn string
		err := database.RunReadTx(ctx, f.tx, func(txCtx context.Context) error {
			var err error
			b, lsn, err = repo.Backlog(txCtx)
			return err
		})
		if err != nil || lsn == "" {
			t.Fatalf("backlog=%+v lsn=%q err=%v", b, lsn, err)
		}
		// 没有配置独立副本时，副本事务回落主库。此时不能把空闲时间解释为重放延迟。
		var lag int64
		err = database.RunReplicaReadTx(ctx, f.tx, func(txCtx context.Context) error {
			var err error
			lag, err = repo.ReplicaLag(txCtx, lsn)
			return err
		})
		if err != nil || lag != 0 {
			t.Fatalf("primary fallback lag=%d err=%v", lag, err)
		}
		return b
	}
	if got := read(); got != (healthdomain.Backlog{}) {
		t.Fatalf("empty backlog: %+v", got)
	}

	// 已处理批次、历史导入时间和回填游标均不代表排队时长。
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO ingest_batch_watermark (website_id,event_count,min_created_at,max_created_at,processed,created_at)
		VALUES ($1,3,'2000-01-01','2000-01-01',true,now()-interval '5 days'),
		       ($1,7,'2000-01-01','2000-01-01',false,now()-interval '6 minutes'),
		       ($1,4,'2000-01-01','2000-01-01',false,now()-interval '1 minute')`, f.site); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO analytics_daily_backfill (website_id,next_at,pending,queued_at)
		VALUES ($1, '2000-01-01', true, now()-interval '25 hours')`, f.site); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got.Batches != 2 || got.RollupSeconds < 360 || got.RollupSeconds > 420 ||
		got.Backfills != 1 || got.BackfillSeconds < 90000 || got.BackfillSeconds > 90060 || got.FailedCompression != 0 {
		t.Fatalf("unexpected queued work: %+v", got)
	}
	if _, err := f.pool.Exec(ctx, `
		UPDATE ingest_batch_watermark SET processed=true;
		UPDATE analytics_daily_backfill SET pending=false`); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != (healthdomain.Backlog{}) {
		t.Fatalf("completed jobs still counted: %+v", got)
	}
}
