package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// UpgradeReport 描述当前连接的实际能力。历史迁移登记不能证明当时已安装扩展。
type UpgradeReport struct {
	Database         string         `json:"database"`
	Schema           string         `json:"schema"`
	PostgresVersion  string         `json:"postgres_version"`
	TimescaleVersion string         `json:"timescale_version,omitempty"`
	ExtensionSchema  string         `json:"extension_schema,omitempty"`
	Preloaded        *bool          `json:"timescale_preloaded"` // 无 pg_read_all_settings 权限时未知
	ReadOnly         bool           `json:"read_only"`
	Pending          []string       `json:"pending_migrations"`
	Tables           []UpgradeTable `json:"tables"`
	Applied          []string       `json:"repaired,omitempty"`
	Ready            bool           `json:"ready"`
}

type UpgradeTable struct {
	Name        string `json:"name"`
	TimeColumn  string `json:"time_column"`
	ChunkDays   int    `json:"target_chunk_days"`
	Hypertable  bool   `json:"hypertable"`
	Compression bool   `json:"compression"`
	Policy      bool   `json:"seven_day_policy"`
	HeapBytes   int64  `json:"heap_bytes,omitempty"`
	Action      string `json:"action"`
	Problem     string `json:"problem,omitempty"`
}

// 表名、分区列及压缩参数来自各座已发布的迁移。命令行只能选择清单中的完整表名。
type timescaleTarget struct {
	name, column         string
	days                 int
	segment, order       string
	lockSQL, compressSQL string
}

var timescaleTargets = []timescaleTarget{
	{
		name: "ingest_website_events", column: "created_at", days: 1,
		segment: "website_id", order: "created_at DESC,session_seq",
		lockSQL: "LOCK TABLE ONLY ingest_website_events IN ACCESS EXCLUSIVE MODE",
		compressSQL: `ALTER TABLE ingest_website_events SET (timescaledb.compress,
			timescaledb.compress_segmentby='website_id', timescaledb.compress_orderby='created_at DESC, session_seq ASC')`,
	},
	{
		name: "ingest_web_vitals", column: "created_at", days: 7,
		segment: "website_id,metric_name", order: "created_at DESC",
		lockSQL: "LOCK TABLE ONLY ingest_web_vitals IN ACCESS EXCLUSIVE MODE",
		compressSQL: `ALTER TABLE ingest_web_vitals SET (timescaledb.compress,
			timescaledb.compress_segmentby='website_id, metric_name', timescaledb.compress_orderby='created_at DESC')`,
	},
	{
		name: "ingest_error_events", column: "occurred_at", days: 7,
		segment: "website_id,issue_id", order: "occurred_at DESC",
		lockSQL: "LOCK TABLE ONLY ingest_error_events IN ACCESS EXCLUSIVE MODE",
		compressSQL: `ALTER TABLE ingest_error_events SET (timescaledb.compress,
			timescaledb.compress_segmentby='website_id, issue_id', timescaledb.compress_orderby='occurred_at DESC')`,
	},
	{name: "analytics_dim_uv_hourly", column: "utc_hour", days: 7,
		lockSQL: "LOCK TABLE ONLY analytics_dim_uv_hourly IN ACCESS EXCLUSIVE MODE"},
	{name: "analytics_cagg_uv_hourly", column: "utc_hour", days: 30,
		lockSQL: "LOCK TABLE ONLY analytics_cagg_uv_hourly IN ACCESS EXCLUSIVE MODE"},
	{name: "analytics_visit_summary", column: "started_at", days: 7,
		lockSQL: "LOCK TABLE ONLY analytics_visit_summary IN ACCESS EXCLUSIVE MODE"},
}

func (spec timescaleTarget) parents() []string {
	if spec.name == "ingest_error_events" {
		return []string{"workspace_websites", "ingest_error_issues"}
	}
	return []string{"workspace_websites"}
}

func CheckDatabaseUpgrade(ctx context.Context, pool *pgxpool.Pool, seats []SeatMigrations) (UpgradeReport, error) {
	var report UpgradeReport
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
			return err
		}
		return inspectUpgrade(ctx, tx, seats, &report)
	})
	return report, err
}

func inspectUpgrade(ctx context.Context, tx pgx.Tx, seats []SeatMigrations, report *UpgradeReport) error {
	var version int
	err := tx.QueryRow(ctx, `
		SELECT current_database(), current_schema(), current_setting('server_version'),
		       current_setting('server_version_num')::int,
		       pg_is_in_recovery() OR current_setting('default_transaction_read_only')::boolean,
		       COALESCE(e.extversion, ''), COALESCE(n.nspname, ''),
		       (SELECT setting ~ '(^|,)\s*("?(\$libdir/)?timescaledb"?)\s*(,|$)'
		        FROM pg_settings WHERE name='shared_preload_libraries')
		FROM (VALUES (1)) AS base(id)
		LEFT JOIN pg_extension e ON e.extname = 'timescaledb'
		LEFT JOIN pg_namespace n ON n.oid = e.extnamespace
	`).Scan(&report.Database, &report.Schema, &report.PostgresVersion, &version, &report.ReadOnly,
		&report.TimescaleVersion, &report.ExtensionSchema, &report.Preloaded)
	if err != nil {
		return fmt.Errorf("inspect database capabilities: %w", err)
	}
	if version/10000 != 18 {
		return errors.New("database upgrade requires PostgreSQL 18")
	}
	if report.Schema == "information_schema" || strings.HasPrefix(report.Schema, "pg_") {
		return errors.New("database upgrade requires an application schema")
	}
	if report.TimescaleVersion != "" && (!strings.HasPrefix(report.TimescaleVersion, "2.") ||
		(report.Preloaded != nil && !*report.Preloaded)) {
		return errors.New("TimescaleDB 2.x must be preloaded before upgrading")
	}
	report.Pending, err = CheckMigrationHistory(ctx, tx, seats)
	if err != nil {
		return err
	}
	if len(report.Pending) > 0 {
		return nil
	}
	report.Tables = make([]UpgradeTable, 0, len(timescaleTargets))
	ready := !report.ReadOnly
	for _, spec := range timescaleTargets {
		t, err := inspectTarget(ctx, tx, report, spec)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", spec.name, err)
		}
		report.Tables = append(report.Tables, t)
		ready = ready && t.Problem == "" && t.Action == "none"
	}
	report.Ready = ready
	return nil
}

// 只接受当前 schema 的实体表；唯一索引的 INCLUDE 列不能代替真正的分区键。
func inspectTarget(ctx context.Context, tx pgx.Tx, r *UpgradeReport, spec timescaleTarget) (UpgradeTable, error) {
	t := UpgradeTable{Name: spec.name, TimeColumn: spec.column, ChunkDays: spec.days, Action: "none"}
	var shape, uniqueOK, owner bool
	err := tx.QueryRow(ctx, `
		SELECT c.relkind = 'r' AND NOT c.relispartition AND c.relpersistence = 'p'
		       AND a.attnotnull AND a.atttypid = 'timestamptz'::regtype,
		       EXISTS (SELECT FROM pg_index i WHERE i.indrelid=c.oid AND i.indisprimary)
		       AND NOT EXISTS (
		           SELECT FROM pg_index i WHERE i.indrelid=c.oid AND i.indisunique AND
		           (NOT i.indisvalid OR NOT EXISTS (
		               SELECT FROM unnest(i.indkey) WITH ORDINALITY k(attnum,pos)
		               WHERE k.pos <= i.indnkeyatts AND k.attnum=a.attnum
		           ))
		       ),
		       pg_has_role(c.relowner, 'USAGE') AND has_schema_privilege(n.oid,'CREATE'),
		       pg_total_relation_size(c.oid)
		FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
		JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname=$3 AND NOT a.attisdropped
		WHERE n.nspname=$1 AND c.relname=$2`, r.Schema, spec.name, spec.column).Scan(&shape, &uniqueOK, &owner, &t.HeapBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Problem = "missing relation or time column"
		return t, nil
	}
	if err != nil {
		return t, err
	}
	switch {
	case !shape:
		t.Problem = "expected a permanent table with a non-null timestamptz partition key"
	case !uniqueOK:
		t.Problem = "missing primary key or incompatible unique index"
	case r.TimescaleVersion != "":
		if err := inspectTimescale(ctx, tx, r.Schema, spec, &t); err != nil {
			return t, err
		}
		if t.Action != "none" && !owner {
			t.Problem = "repair requires table ownership and CREATE on the schema"
		} else if t.Action == "convert" {
			for _, parent := range spec.parents() {
				var canLock bool
				if err := tx.QueryRow(ctx, `
					SELECT COALESCE(has_table_privilege(to_regclass(format('%I.%I',$1::text,$2::text)),
					    'MAINTAIN, UPDATE, DELETE, TRUNCATE'), false)`, r.Schema, parent).Scan(&canLock); err != nil {
					return t, err
				}
				if !canLock {
					t.Problem = "missing parent table or insufficient lock privileges on " + parent
					break
				}
			}
		}
	}
	return t, nil
}

func inspectTimescale(ctx context.Context, tx pgx.Tx, schema string, spec timescaleTarget, t *UpgradeTable) error {
	var dimensionOK bool
	err := tx.QueryRow(ctx, `
		SELECT h.compression_enabled, h.num_dimensions=1 AND EXISTS (
			SELECT FROM timescaledb_information.dimensions d
			WHERE d.hypertable_schema=h.hypertable_schema AND d.hypertable_name=h.hypertable_name
			  AND d.column_name=$3 AND d.time_interval=$4::int * interval '1 day')
		FROM timescaledb_information.hypertables h
		WHERE h.hypertable_schema=$1 AND h.hypertable_name=$2`, schema, spec.name, spec.column, spec.days).Scan(&t.Compression, &dimensionOK)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Action = "convert"
		return nil
	}
	if err != nil {
		return err
	}
	t.Hypertable = true
	t.HeapBytes = 0
	var policies, retention int
	err = tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE proc_name='policy_compression'),
		       count(*) FILTER (WHERE proc_name='policy_compression' AND scheduled
		            AND (config->>'compress_after')::interval=interval '7 days')=1,
		       count(*) FILTER (WHERE proc_name='policy_retention' AND scheduled)
		FROM timescaledb_information.jobs WHERE hypertable_schema=$1 AND hypertable_name=$2`, schema, spec.name).Scan(&policies, &t.Policy, &retention)
	if err != nil {
		return err
	}
	switch {
	case !dimensionOK:
		t.Problem = "unexpected partition key or chunk interval"
	case retention > 0:
		t.Problem = "automatic retention bypasses application watermarks"
	case spec.segment == "":
		if t.Compression || policies > 0 {
			t.Problem = "unexpected compression on a rollup table"
		}
		return nil
	case policies > 1 || (policies > 0 && !t.Policy):
		t.Problem = "unexpected or disabled compression policy"
	case !t.Compression:
		t.Action = "enable_compression"
	default:
		var matches bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT FROM timescaledb_information.hypertable_compression_settings
			    WHERE hypertable=pg_catalog.format('%I.%I',$1::text,$2::text)::regclass
			    AND segmentby=$3 AND orderby=$4)`, schema, spec.name, spec.segment, spec.order).Scan(&matches); err != nil {
			return err
		}
		if !matches {
			t.Problem = "unexpected compression settings"
		} else if !t.Policy {
			t.Action = "add_policy"
		}
	}
	return nil
}

// RepairTimescale 只补齐历史条件迁移跳过的能力，不重跑修改主键的旧迁移。
// 共享启动迁移的会话锁。逐表提交，失败时保留已经验收过的表，重试从当前目录状态继续。
func RepairTimescale(ctx context.Context, pool *pgxpool.Pool, seats []SeatMigrations, table string) (UpgradeReport, error) {
	var report UpgradeReport
	if table != "" {
		found := false
		for _, spec := range timescaleTargets {
			if spec.name == table {
				found = true
				break
			}
		}
		if !found {
			return report, errors.New("unknown TimescaleDB target table")
		}
	}
	err := withMigrationLock(ctx, pool, func(conn *pgxpool.Conn) error {
		if err := migrationTx(ctx, conn, func(tx pgx.Tx) error { return inspectUpgrade(ctx, tx, seats, &report) }); err != nil {
			return err
		}
		if report.ReadOnly {
			return errors.New("database is read-only")
		}
		if len(report.Pending) > 0 {
			return errors.New("apply pending schema migrations before TimescaleDB repair")
		}
		if report.TimescaleVersion == "" {
			return errors.New("TimescaleDB extension is not installed in the target database")
		}
		for _, t := range report.Tables {
			if (table == "" || table == t.Name) && t.Problem != "" {
				return fmt.Errorf("cannot repair %s: %s", t.Name, t.Problem)
			}
		}
		for i, spec := range timescaleTargets {
			if (table != "" && table != spec.name) || report.Tables[i].Action == "none" {
				continue
			}
			var verified UpgradeTable
			err := migrationTx(ctx, conn, func(tx pgx.Tx) error {
				if err := repairTarget(ctx, tx, &report, spec, !report.Tables[i].Hypertable); err != nil {
					return err
				}
				var err error
				verified, err = inspectTarget(ctx, tx, &report, spec)
				if err != nil {
					return err
				}
				if verified.Problem != "" || verified.Action != "none" {
					return fmt.Errorf("verification failed (action=%s, problem=%s)", verified.Action, verified.Problem)
				}
				return nil
			})
			if err != nil {
				return fmt.Errorf("repair %s: %w", spec.name, err)
			}
			report.Tables[i] = verified
			report.Applied = append(report.Applied, spec.name)
		}
		report.Ready = true
		for _, t := range report.Tables {
			if t.Action != "none" || t.Problem != "" {
				report.Ready = false
				break
			}
		}
		return nil
	})
	return report, err
}

func repairTarget(ctx context.Context, tx pgx.Tx, r *UpgradeReport, spec timescaleTarget, convert bool) error {
	exec := func(sql string, args ...any) error { _, err := tx.Exec(ctx, sql, args...); return err }
	rel := pgx.Identifier{r.Schema, spec.name}.Sanitize()
	// DDL 使用固定语句。将临时 schema 显式置后，避免同名临时表优先于业务表。
	if err := exec(`SELECT set_config('search_path', format('%I, %I, pg_temp', $1::text, $2::text), true)`,
		r.Schema, r.ExtensionSchema); err != nil {
		return err
	}
	// 按相同顺序锁定外键父表，避免 migrate_data 与并发父表更新发生反向等待。
	if convert {
		if err := exec("LOCK TABLE workspace_websites IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if spec.name == "ingest_error_events" {
			if err := exec("LOCK TABLE ingest_error_issues IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return err
			}
		}
	}
	if err := exec(spec.lockSQL); err != nil {
		return err
	}
	current, err := inspectTarget(ctx, tx, r, spec)
	if err != nil {
		return err
	}
	if current.Problem != "" {
		return errors.New(current.Problem)
	}
	if !current.Hypertable {
		if !convert {
			return errors.New("hypertable changed during repair, run the preflight again")
		}
		if err := exec(`SELECT create_hypertable($1::regclass, $2::name,
			chunk_time_interval => $3::int * interval '1 day', migrate_data => TRUE, if_not_exists => TRUE)`,
			rel, spec.column, spec.days); err != nil {
			return err
		}
	}
	if spec.segment == "" {
		return nil
	}
	if !current.Compression {
		if err := exec(spec.compressSQL); err != nil {
			return err
		}
	}
	if !current.Policy {
		return exec("SELECT add_compression_policy($1::regclass, INTERVAL '7 days', if_not_exists => TRUE)", rel)
	}
	return nil
}
