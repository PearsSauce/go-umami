package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationLockKey 在启动迁移和显式数据库维护间共享，防止同一数据库并发执行结构变更。
const migrationLockKey = "umami.schema_migrations"

var (
	ErrMigrationChecksumMismatch  = errors.New("database: applied migration checksum mismatch")
	ErrUnknownMigrationVersion    = errors.New("database: applied migration not present in this build")
	ErrDuplicateMigrationVersion  = errors.New("database: duplicate embedded migration version")
	ErrIncompleteMigrationHistory = errors.New("database: incomplete migration history, verify or restore schema_migrations before upgrading")
)

// SeatMigrations 描述单个座内嵌的编号迁移文件系统，按 cmd/fx/modules.go AllModules 顺序执行。
type SeatMigrations struct {
	Seat string
	FS   fs.FS
}

type embeddedMigration struct {
	version  string
	checksum string
	upSQL    string
}

// CheckMigrationHistory 只读检查当前 schema，空库只返回待执行版本。结果按内嵌清单执行顺序排列。
// 需要与后续操作互斥时，调用方应在同一事务持有 umami.schema_migrations 咨询锁。
func CheckMigrationHistory(ctx context.Context, db Executor, seats []SeatMigrations) ([]string, error) {
	pending, err := migrationPlan(ctx, db, seats)
	if err != nil {
		return nil, err
	}
	versions := make([]string, len(pending))
	for i, m := range pending {
		versions[i] = m.version
	}
	return versions, nil
}

// RunEmbeddedMigrations 必须先核验所有历史记录再执行第一条 DDL，防止后一个座的历史损坏时前一个座已提交。
// 保留每份迁移独立提交的边界，跨事务互斥由同一条连接持有的会话锁保证。
func RunEmbeddedMigrations(ctx context.Context, pool *pgxpool.Pool, seats []SeatMigrations) (int, error) {
	var applied int
	err := withMigrationLock(ctx, pool, func(conn *pgxpool.Conn) error {
		var err error
		applied, err = runMigrations(ctx, conn, seats)
		return err
	})
	return applied, err
}

// withMigrationLock 在事务前串行化迁移，保证等待中的副本在前一副本提交后才取得预检快照。
// 等待同库中的其他升级任务最多 15 秒，DDL 自身的锁等待仍由 migrationTx 限制为 2 秒。
func withMigrationLock(ctx context.Context, pool *pgxpool.Pool, fn func(*pgxpool.Conn) error) error {
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := pool.Acquire(wait)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	// 连接被取消后，服务端的阻塞锁请求仍可能等待。短轮询保证服务端没有遗留等待者。
	for {
		var acquired bool
		err := conn.QueryRow(wait, "SELECT pg_try_advisory_lock(hashtext($1))", migrationLockKey).Scan(&acquired)
		if err != nil {
			// 响应丢失时无法确定是否已持锁。
			_ = conn.Conn().Close(context.Background())
			return fmt.Errorf("acquire migration advisory lock: %w", err)
		}
		if acquired {
			break
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("acquire migration advisory lock: %w", wait.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	cancel()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var released bool
		_ = conn.QueryRow(cleanup, "SELECT pg_advisory_unlock(hashtext($1))", migrationLockKey).Scan(&released)
		if !released {
			_ = conn.Conn().Close(cleanup)
		}
	}()

	return fn(conn)
}

func runMigrations(ctx context.Context, conn *pgxpool.Conn, seats []SeatMigrations) (int, error) {
	var pending []embeddedMigration
	err := migrationTx(ctx, conn, func(tx pgx.Tx) error {
		plan, err := migrationPlan(ctx, tx, seats)
		if err != nil {
			return err
		}
		pending = plan
		if len(pending) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version TEXT PRIMARY KEY,
				checksum VARCHAR(64) NOT NULL,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("preflight migrations: %w", err)
	}

	for i, m := range pending {
		err := migrationTx(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, m.upSQL); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)", m.version, m.checksum)
			return err
		})
		if err != nil {
			return i, fmt.Errorf("apply migration %s: %w", m.version, err)
		}
	}
	return len(pending), nil
}

func migrationTx(ctx context.Context, conn *pgxpool.Conn, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		// 为耗时 DDL 同时设置服务端时限，客户端断开后也不会无限持锁。保留管理员设置的更短时限。
		var ms *int64
		if deadline, ok := ctx.Deadline(); ok {
			remaining := min(max(time.Until(deadline).Milliseconds(), 1), 2147483647)
			ms = &remaining
		}
		if _, err := tx.Exec(ctx, `
			SELECT set_config(name, LEAST(NULLIF(setting::bigint,0),
			    CASE name WHEN 'lock_timeout' THEN 2000 ELSE $1::bigint END)::text, true)
			FROM pg_settings WHERE name='lock_timeout' OR (name='statement_timeout' AND $1::bigint IS NOT NULL)
		`, ms); err != nil {
			return err
		}
		return fn(tx)
	})
}

func migrationPlan(ctx context.Context, db Executor, seats []SeatMigrations) ([]embeddedMigration, error) {
	files, err := loadMigrations(seats)
	if err != nil {
		return nil, err
	}
	// 隔离 schema 与 public 同时在 search_path 中时，只认可当前 schema 的迁移历史。
	var exists, initialized bool
	if err := db.QueryRow(ctx, `
		SELECT to_regclass(format('%I.schema_migrations', current_schema())) IS NOT NULL,
		       EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
		               WHERE n.nspname=current_schema() AND c.relname IN
		               ('iam_users','workspace_websites','ingest_website_events','ingest_web_vitals',
		                'ingest_error_events','analytics_dim_uv_hourly','analytics_cagg_uv_hourly','analytics_visit_summary'))
	`).Scan(&exists, &initialized); err != nil {
		return nil, fmt.Errorf("locate migration history: %w", err)
	}
	if !exists {
		if initialized {
			return nil, ErrIncompleteMigrationHistory
		}
		return files, nil
	}

	rows, err := db.Query(ctx, "SELECT version, checksum FROM schema_migrations ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("load migration history: %w", err)
	}
	defer rows.Close()
	remaining := make(map[string]string, len(files))
	for _, m := range files {
		remaining[m.version] = m.checksum
	}
	var unknown error
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("scan migration history: %w", err)
		}
		want, ok := remaining[version]
		if !ok {
			// 先校验已知版本，避免旧清单中缺少的版本掩盖历史校验和错误。
			if unknown == nil {
				unknown = fmt.Errorf("%w: %s", ErrUnknownMigrationVersion, version)
			}
			continue
		}
		if checksum != want {
			return nil, fmt.Errorf("%w: %s (db=%s file=%s)", ErrMigrationChecksumMismatch, version, checksum, want)
		}
		delete(remaining, version)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read migration history: %w", err)
	}
	if unknown != nil {
		return nil, unknown
	}
	if initialized && len(remaining) == len(files) {
		return nil, ErrIncompleteMigrationHistory
	}

	// 单个座可以在其他座升级后追加文件。以版本集合比较，不能将全局迁移顺序当作已执行前缀。
	pending := make([]embeddedMigration, 0, len(remaining))
	missing := make(map[string]string)
	for _, m := range files {
		seat, _, _ := strings.Cut(m.version, "/")
		if _, ok := remaining[m.version]; ok {
			pending = append(pending, m)
			missing[seat] = m.version
		} else if gap, ok := missing[seat]; ok {
			return nil, fmt.Errorf("%w: missing %s before %s", ErrIncompleteMigrationHistory, gap, m.version)
		}
	}
	return pending, nil
}

func loadMigrations(seats []SeatMigrations) ([]embeddedMigration, error) {
	var plan []embeddedMigration
	seen := make(map[string]string)
	for _, seat := range seats {
		files, err := collectSQLFiles(seat.FS)
		if err != nil {
			return nil, fmt.Errorf("collect migrations for %s: %w", seat.Seat, err)
		}
		for _, filePath := range files {
			name := path.Base(filePath)
			version := seat.Seat + "/" + name
			// 同一座的相同编号即使文件名不同也会导致执行顺序冲突。
			key := version
			if prefix, _, ok := strings.Cut(name, "_"); ok {
				if n, err := strconv.ParseUint(prefix, 10, 64); err == nil {
					key = seat.Seat + "/" + strconv.FormatUint(n, 10)
				}
			}
			if other, ok := seen[key]; ok {
				return nil, fmt.Errorf("%w: %s, %s", ErrDuplicateMigrationVersion, other, version)
			}
			seen[key] = version
			raw, err := fs.ReadFile(seat.FS, filePath)
			if err != nil {
				return nil, fmt.Errorf("read %s/%s: %w", seat.Seat, filePath, err)
			}
			upSQL := extractGooseUpSection(string(raw))
			sum := sha256.Sum256([]byte(strings.TrimSpace(upSQL)))
			plan = append(plan, embeddedMigration{version: version, checksum: hex.EncodeToString(sum[:]), upSQL: upSQL})
		}
	}
	return plan, nil
}

func collectSQLFiles(fsys fs.FS) ([]string, error) {
	var files []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(p, ".sql") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func extractGooseUpSection(raw string) string {
	if idx := strings.Index(raw, "-- +goose Down"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.ReplaceAll(raw, "-- +goose Up", "")
}
