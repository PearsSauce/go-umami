package golden_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	"umami-go/shared/infrastructure/database"
)

// 扩展在数据库级生效。只有新建空库才能复现先在普通 PG 执行过条件迁移、再安装扩展的路径。
func newUpgradeDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn, ok := os.LookupEnv("TEST_TIMESCALE_DATABASE_URL")
	if !ok {
		t.Skip("set TEST_TIMESCALE_DATABASE_URL to run TimescaleDB upgrade tests")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil || strings.TrimSpace(dsn) == "" {
		t.Fatal("invalid TEST_TIMESCALE_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var supported bool
	if err := admin.QueryRow(ctx, `SELECT current_setting('server_version_num')::int / 10000 = 18
		AND EXISTS (SELECT 1 FROM pg_extension WHERE extname='timescaledb')`).Scan(&supported); err != nil || !supported {
		t.Fatalf("expected test host running PostgreSQL 18 with TimescaleDB, err=%v", err)
	}

	name := "p8_upgrade_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident+" TEMPLATE template0"); err != nil {
		t.Fatalf("test host must grant CREATEDB: %v", err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanup, "DROP DATABASE "+ident); err != nil {
			t.Errorf("cleanup %s: %v", name, err)
		}
	})
	cfg.ConnConfig.Database = name
	cfg.ConnConfig.RuntimeParams["search_path"] = "public"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.MaxConns = max(2, cfg.MaxConns)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var empty bool
	if err := pool.QueryRow(ctx, `SELECT current_database() = $1 AND current_schema() = 'public'
		AND to_regclass('public.schema_migrations') IS NULL
		AND NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname='timescaledb')`, name).Scan(&empty); err != nil || !empty {
		t.Fatalf("expected an isolated empty database %s, err=%v", name, err)
	}
	return pool
}

// 逐表比较全部行，包含位图、主键和原迁移校验和。只校验总数会漏掉等量丢失和重复。
func upgradeSnapshot(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	for _, name := range []string{
		"schema_migrations", "ingest_website_events", "ingest_web_vitals", "ingest_error_events",
		"analytics_dim_uv_hourly", "analytics_cagg_uv_hourly", "analytics_visit_summary",
	} {
		var content string
		query := "SELECT jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r))::text FROM " + pgx.Identifier{name}.Sanitize() + " r"
		if err := pool.QueryRow(t.Context(), query).Scan(&content); err != nil {
			t.Fatalf("snapshot %s: %v", name, err)
		}
		snapshot[name] = content
	}
	return snapshot
}

func TestPhase8TimescaleUpgradePG18(t *testing.T) {
	pool := newUpgradeDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	seats := fxapp.OrderedSeatMigrations()
	empty, err := database.CheckDatabaseUpgrade(ctx, pool, seats)
	if err != nil || empty.Ready || len(empty.Pending) == 0 {
		t.Fatalf("empty database preflight %+v err=%v", empty, err)
	}
	var untouched bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('public.schema_migrations') IS NULL").Scan(&untouched); err != nil || !untouched {
		t.Fatalf("preflight must not create schema_migrations, err=%v", err)
	}
	if n, err := database.RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != len(empty.Pending) {
		t.Fatalf("prepare plain PG18, applied=%d err=%v", n, err)
	}
	plain, err := database.CheckDatabaseUpgrade(ctx, pool, seats)
	if err != nil || !plain.Ready || plain.TimescaleVersion != "" || len(plain.Pending) != 0 {
		t.Fatalf("plain PG18 preflight %+v err=%v", plain, err)
	}
	if _, err := database.RepairTimescale(ctx, pool, seats, ""); err == nil {
		t.Fatal("repair must require an installed extension")
	}

	f := historyFixtureWithPool(t, pool, database.NewPoolManager(pool, nil), "Asia/Kathmandu")
	// 同实例的其他数据库也会影响 pg_snapshot_xmin。等本轮所有批次安全后只汇总一次。
	roll := func() {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for {
			var ready bool
			if err := pool.QueryRow(wait, `SELECT bool_and(commit_xid < pg_snapshot_xmin(pg_current_snapshot()))
				FROM ingest_batch_watermark WHERE NOT processed`).Scan(&ready); err != nil {
				t.Fatalf("wait for committed batches: %v", err)
			}
			if ready {
				f.roll(t)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// 让所有旧分片的结束时间都早于压缩阈值，同时跨越加德满都的当地午夜。
	old := time.Now().UTC().AddDate(0, 0, -28)
	at := time.Date(old.Year(), old.Month(), old.Day(), 18, 14, 0, 0, time.UTC)
	session := uuid.New()
	f.add(t, at, session)
	roll()
	f.add(t, at.Add(2*time.Minute), session)
	f.add(t, at.Add(3*time.Minute), uuid.New())
	roll()
	f.checkTotals(t, 3, 2)
	if _, err := pool.Exec(ctx, `INSERT INTO ingest_web_vitals
		(id, website_id, session_id, metric_name, metric_value, rating, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'LCP', 200, 'good', $3)`, f.site, session, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH issue AS (
		INSERT INTO ingest_error_issues(id, website_id, fingerprint, first_seen_at, last_seen_at)
		VALUES (gen_random_uuid(), $1, 'upgrade', $3, $3) RETURNING id, website_id
	)
	INSERT INTO ingest_error_events(id, issue_id, website_id, session_id, occurred_at)
	SELECT gen_random_uuid(), id, website_id, $2, $3 FROM issue`, f.site, session, at); err != nil {
		t.Fatal(err)
	}
	before := upgradeSnapshot(t, pool)
	checkData := func() {
		t.Helper()
		for name, content := range upgradeSnapshot(t, pool) {
			if content != before[name] {
				t.Fatalf("upgrade changed stored data in %s", name)
			}
		}
		f.checkTotals(t, 3, 2)
	}

	if _, err := pool.Exec(ctx, "CREATE EXTENSION timescaledb"); err != nil {
		t.Fatal(err)
	}
	if n, err := database.RunEmbeddedMigrations(ctx, pool, seats); err != nil || n != 0 {
		t.Fatalf("historical migrations re-executed, applied=%d err=%v", n, err)
	}
	var converted int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM timescaledb_information.hypertables WHERE hypertable_schema=current_schema()").Scan(&converted); err != nil || converted != 0 {
		t.Fatalf("historical migrations unexpectedly converted %d tables, err=%v", converted, err)
	}

	checkLayout := func(wantTables, wantCompression, wantPolicies int) {
		t.Helper()
		report, err := database.CheckDatabaseUpgrade(ctx, pool, seats)
		if err != nil || report.TimescaleVersion == "" || len(report.Pending) != 0 || len(report.Tables) != 6 {
			t.Fatalf("preflight %+v err=%v", report, err)
		}
		var tables, compression, policies int
		for _, table := range report.Tables {
			if table.Hypertable {
				tables++
				if wantTables == 1 && table.Name != "ingest_website_events" {
					t.Fatalf("single-table repair also changed %s", table.Name)
				}
			}
			if table.Compression {
				compression++
			}
			if table.Policy {
				policies++
			}
		}
		if report.Ready != (wantTables == 6 && wantPolicies == 3) {
			t.Fatalf("incorrect readiness after conversion: %+v", report)
		}
		if tables != wantTables || compression != wantCompression || policies != wantPolicies {
			t.Fatalf("want %d hypertables, %d compressed, %d policies; got %+v", wantTables, wantCompression, wantPolicies, report.Tables)
		}
	}
	checkLayout(0, 0, 0)
	if _, err := database.RepairTimescale(ctx, pool, seats, "schema_migrations"); err == nil {
		t.Fatal("repair must reject unrelated tables")
	}

	repair := func(table string, wantApplied int) {
		t.Helper()
		report, err := database.RepairTimescale(ctx, pool, seats, table)
		if err != nil || len(report.Applied) != wantApplied || (table != "" && (len(report.Applied) != 1 || report.Applied[0] != table)) {
			t.Fatalf("repair %q expected %d applied, got %v, err=%v", table, wantApplied, report.Applied, err)
		}
	}
	repair("ingest_website_events", 1)
	checkLayout(1, 1, 1)

	// INCLUDE 不参与唯一性。补迁不得删改此索引或把覆盖列当作分区键。
	if _, err := pool.Exec(ctx, "CREATE UNIQUE INDEX incompatible_vitals_id ON ingest_web_vitals (id) INCLUDE (created_at)"); err != nil {
		t.Fatal(err)
	}
	incompatible, err := database.CheckDatabaseUpgrade(ctx, pool, seats)
	if err != nil || incompatible.Ready {
		t.Fatalf("expected blocked preflight for incompatible index: %+v err=%v", incompatible, err)
	}
	var problem string
	for _, table := range incompatible.Tables {
		if table.Name == "ingest_web_vitals" {
			problem = table.Problem
		}
	}
	if !strings.Contains(problem, "unique index") {
		t.Fatalf("expected an incompatible index warning, got %q", problem)
	}
	if _, err := database.RepairTimescale(ctx, pool, seats, ""); err == nil {
		t.Fatal("incompatible unique index accepted")
	}
	if _, err := pool.Exec(ctx, "DROP INDEX incompatible_vitals_id"); err != nil {
		t.Fatal(err)
	}
	checkLayout(1, 1, 1)
	checkData()

	// 锁住第三张表，验证第二张已提交、第三张超时回滚。释放锁后只需重试剩余四张。
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(ctx, "LOCK TABLE ingest_error_events IN ROW EXCLUSIVE MODE"); err != nil {
		_ = blocker.Rollback(ctx)
		t.Fatal(err)
	}
	lockCtx, stop := context.WithTimeout(ctx, 8*time.Second)
	partial, repairErr := database.RepairTimescale(lockCtx, pool, seats, "")
	stop()
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(repairErr, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("expected bounded lock wait, got %v", repairErr)
	}
	if partial.Ready || len(partial.Applied) != 1 || partial.Applied[0] != "ingest_web_vitals" {
		t.Fatalf("unexpected partial repair %+v", partial)
	}
	checkLayout(2, 2, 2)
	checkData()

	repair("", 4)
	checkLayout(6, 3, 3)
	checkTimescaleLayout(t, pool)
	checkData()

	// 不允许把人为停用的策略当成缺失策略，也不能自动清理绕过业务水位的留存任务。
	for _, drift := range []struct{ apply, undo, target string }{
		{
			`SELECT alter_job(job_id, scheduled => FALSE) FROM timescaledb_information.jobs
			  WHERE hypertable_name='ingest_web_vitals' AND proc_name='policy_compression'`,
			`SELECT alter_job(job_id, scheduled => TRUE) FROM timescaledb_information.jobs
			  WHERE hypertable_name='ingest_web_vitals' AND proc_name='policy_compression'`,
			"ingest_web_vitals",
		},
		{
			"SELECT add_retention_policy('analytics_visit_summary', INTERVAL '100 years')",
			"SELECT remove_retention_policy('analytics_visit_summary')",
			"analytics_visit_summary",
		},
	} {
		if _, err := pool.Exec(ctx, drift.apply); err != nil {
			t.Fatal(err)
		}
		report, err := database.RepairTimescale(ctx, pool, seats, "")
		if err == nil || report.Ready || len(report.Applied) != 0 {
			t.Fatalf("unexpected automatic policy change on %s: %+v err=%v", drift.target, report, err)
		}
		var blocked bool
		for _, target := range report.Tables {
			if target.Name == drift.target && target.Problem != "" {
				blocked = true
			}
		}
		if !blocked {
			t.Fatalf("unexpected policy on %s was not identified: %v", drift.target, err)
		}
		if _, err := pool.Exec(ctx, drift.undo); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, "SELECT remove_compression_policy('ingest_website_events')"); err != nil {
		t.Fatal(err)
	}
	checkLayout(6, 3, 2)
	repair("", 1)
	checkLayout(6, 3, 3)
	checkTimescaleLayout(t, pool)

	// 重入时比较调度任务 ID，防止重复创建策略或删除再重建。
	jobs := func() []int32 {
		t.Helper()
		var ids []int32
		if err := pool.QueryRow(ctx, `SELECT array_agg(job_id ORDER BY job_id)
			FROM timescaledb_information.jobs WHERE hypertable_schema=current_schema() AND proc_name='policy_compression'`).Scan(&ids); err != nil || len(ids) != 3 {
			t.Fatalf("compression jobs %v, err=%v", ids, err)
		}
		return ids
	}
	previous := jobs()
	repair("", 0)
	if ids := jobs(); !slices.Equal(ids, previous) {
		t.Fatalf("replay replaced jobs %v with %v", previous, ids)
	}
	checkTimescaleLayout(t, pool)
	checkData()

	// 直接运行补迁创建的策略，验证实际任务能处理存量数据，避免只核对调度目录。
	for _, id := range previous {
		if _, err := pool.Exec(ctx, "CALL run_job($1)", id); err != nil {
			t.Fatalf("execute compression job %d: %v", id, err)
		}
	}
	var compressed int
	if err := pool.QueryRow(ctx, `SELECT count(DISTINCT hypertable_name) FROM timescaledb_information.chunks
		WHERE hypertable_schema=current_schema() AND is_compressed
		AND hypertable_name IN ('ingest_website_events','ingest_web_vitals','ingest_error_events')`).
		Scan(&compressed); err != nil || compressed != 3 {
		t.Fatalf("policy compressed %d tables, err=%v", compressed, err)
	}
	checkData()
}
