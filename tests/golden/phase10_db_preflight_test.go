package golden_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	"umami-go/shared/infrastructure/database"
)

// 模拟新版本多出一项迁移。发现历史问题后即使新表本身可创建，也不允许提交它。
func withPreflightMarker() []database.SeatMigrations {
	return append(fxapp.OrderedSeatMigrations(), database.SeatMigrations{
		Seat: "test.preflight",
		FS:   fstest.MapFS{"001_marker.sql": {Data: []byte("CREATE TABLE preflight_marker(id int PRIMARY KEY)")}},
	})
}

func assertBlockedBeforeDDL(t *testing.T, pool *pgxpool.Pool, reason string) {
	t.Helper()
	report, n, err := database.PrepareDatabase(t.Context(), pool, withPreflightMarker(), true)
	if err == nil || !strings.Contains(err.Error(), reason) || n != 0 || report.Status != database.UpgradeBlocked || report.Ready {
		t.Fatalf("expected %s to block migration: applied=%d report=%+v err=%v", reason, n, report, err)
	}
	var absent bool
	if err := pool.QueryRow(t.Context(), "SELECT to_regclass('preflight_marker') IS NULL").Scan(&absent); err != nil || !absent {
		t.Fatalf("unsafe partial DDL: absent=%t err=%v", absent, err)
	}
}

func TestPhase10DatabasePreflightPG18(t *testing.T) {
	pool, _, cleanup := openP0TestSchema(t, "p10_checks")
	defer cleanup()
	ctx := t.Context()
	seats := fxapp.OrderedSeatMigrations()
	cfg := pool.Config()
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.MaxConns = 1
	reader, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	assertBlockedBeforeDDL(t, reader, "read-only")
	if report, _, err := database.PrepareDatabase(ctx, pool, withPreflightMarker(), false); err == nil || report.Status != database.UpgradeBlocked {
		t.Fatalf("disabled auto-migrate accepted pending schema: %+v err=%v", report, err)
	}

	// 恢复到 vitals 001 的单列主键。只允许框架已知、即将被 002 扩展的键。
	if _, err := pool.Exec(ctx, `
		ALTER TABLE ingest_web_vitals DROP CONSTRAINT ingest_web_vitals_pkey;
		ALTER TABLE ingest_web_vitals ADD PRIMARY KEY (id);
		DELETE FROM schema_migrations WHERE version='ingest.vitals/002_vitals_hypertable.sql';
		CREATE UNIQUE INDEX unexpected_vitals_id ON ingest_web_vitals(id) INCLUDE (created_at)`); err != nil {
		t.Fatal(err)
	}
	assertBlockedBeforeDDL(t, pool, "unique index")
	if _, err := pool.Exec(ctx, "DROP INDEX unexpected_vitals_id"); err != nil {
		t.Fatal(err)
	}
	if report, n, err := database.PrepareDatabase(ctx, pool, seats, true); err != nil || n != 1 || !report.Ready || report.Status != database.UpgradeDegraded {
		t.Fatalf("legacy upgrade: applied=%d report=%+v err=%v", n, report, err)
	}
	if _, err := pool.Exec(ctx, `
		ALTER TABLE ingest_web_vitals DROP CONSTRAINT ingest_web_vitals_pkey;
		ALTER TABLE ingest_web_vitals ADD PRIMARY KEY (created_at)`); err != nil {
		t.Fatal(err)
	}
	assertBlockedBeforeDDL(t, pool, "primary key")
	if _, err := pool.Exec(ctx, "UPDATE schema_migrations SET checksum='bad' WHERE version='ingest.vitals/002_vitals_hypertable.sql'"); err != nil {
		t.Fatal(err)
	}
	if report, n, err := database.PrepareDatabase(ctx, pool, seats, true); !errors.Is(err, database.ErrMigrationChecksumMismatch) || n != 0 || report.Status != database.UpgradeBlocked {
		t.Fatalf("checksum mismatch: applied=%d report=%+v err=%v", n, report, err)
	}
}

func TestPhase10TimescalePreflightPG18(t *testing.T) {
	pool := newUpgradeDatabase(t)
	ctx := t.Context()
	seats := fxapp.OrderedSeatMigrations()
	cfg := pool.Config()
	cfg.MaxConns = 1
	single, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	if report, n, err := database.PrepareDatabase(ctx, single, seats, false); err == nil || n != 0 || len(report.Pending) == 0 || report.Status != database.UpgradeBlocked {
		t.Fatalf("empty schema without DDL: applied=%d report=%+v err=%v", n, report, err)
	}
	var untouched bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NULL").Scan(&untouched); err != nil || !untouched {
		t.Fatalf("preflight wrote migration history: %v", err)
	}
	if report, n, err := database.PrepareDatabase(ctx, single, seats, true); err != nil || n == 0 || !report.Ready || report.Status != database.UpgradeDegraded {
		t.Fatalf("empty schema migration: applied=%d report=%+v err=%v", n, report, err)
	}
	if _, err := pool.Exec(ctx, "CREATE EXTENSION timescaledb"); err != nil {
		t.Fatal(err)
	}
	if report, n, err := database.PrepareDatabase(ctx, single, seats, true); err != nil || n != 0 || report.Ready || report.Status != database.UpgradeDegraded || report.Tables[0].Hypertable {
		t.Fatalf("extension added later: applied=%d report=%+v err=%v", n, report, err)
	}
	if _, err := database.RepairTimescale(ctx, single, seats, "ingest_website_events"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "SELECT add_retention_policy('ingest_website_events', INTERVAL '100 years')"); err != nil {
		t.Fatal(err)
	}
	assertBlockedBeforeDDL(t, single, "automatic retention")
	if report, _, err := database.PrepareDatabase(ctx, single, seats, false); err == nil || report.Status != database.UpgradeBlocked {
		t.Fatalf("dangerous policy before import: report=%+v err=%v", report, err)
	}
	if report, err := database.RepairTimescale(ctx, single, seats, "ingest_web_vitals"); err == nil || len(report.Applied) > 0 || report.Status != database.UpgradeBlocked {
		t.Fatalf("unrelated repair must respect global blockers: %+v err=%v", report, err)
	}
	if _, err := pool.Exec(ctx, "SELECT remove_retention_policy('ingest_website_events')"); err != nil {
		t.Fatal(err)
	}
	if report, err := database.RepairTimescale(ctx, single, seats, ""); err != nil || !report.Ready || report.Status != database.UpgradeReady {
		t.Fatalf("after repair: %+v err=%v", report, err)
	}
	if report, n, err := database.PrepareDatabase(ctx, single, withPreflightMarker(), true); err != nil || n != 1 || !report.Ready || report.Status != database.UpgradeReady {
		t.Fatalf("safe migration after repair: applied=%d report=%+v err=%v", n, report, err)
	}
}
