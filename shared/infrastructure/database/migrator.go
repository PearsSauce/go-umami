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
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrMigrationChecksumMismatch 表示已应用的迁移文件被改动语义导致校验和不一致（通则 §7.2）。
var ErrMigrationChecksumMismatch = errors.New("database: applied migration checksum mismatch")

// SeatMigrations 描述单个座内嵌的编号迁移文件系统，按 cmd/fx/modules.go AllModules 顺序执行。
type SeatMigrations struct {
	Seat string
	FS   fs.FS
}

// RunEmbeddedMigrations 按组合根声明顺序执行全部座的内嵌 SQL 迁移，并强校验历史迁移 SHA-256 校验和。
// 使用数据库连接级 advisory lock 防止多副本同时启动并发执行 DDL。
func RunEmbeddedMigrations(ctx context.Context, pool *pgxpool.Pool, seats []SeatMigrations) (int, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtext('umami.schema_migrations'))"); err != nil {
		return 0, fmt.Errorf("acquire migration advisory lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock(hashtext('umami.schema_migrations'))")
	}()

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			checksum VARCHAR(64) NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}

	appliedCount := 0
	for _, seat := range seats {
		files, err := collectSQLFiles(seat.FS)
		if err != nil {
			return appliedCount, fmt.Errorf("collect migrations for %s: %w", seat.Seat, err)
		}
		for _, filePath := range files {
			raw, err := fs.ReadFile(seat.FS, filePath)
			if err != nil {
				return appliedCount, fmt.Errorf("read %s/%s: %w", seat.Seat, filePath, err)
			}
			upSQL := extractGooseUpSection(string(raw))
			sum := sha256.Sum256([]byte(strings.TrimSpace(upSQL)))
			checksum := hex.EncodeToString(sum[:])
			version := seat.Seat + "/" + path.Base(filePath)

			var existingChecksum string
			err = conn.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = $1`, version).Scan(&existingChecksum)
			if err == nil {
				if existingChecksum != checksum {
					return appliedCount, fmt.Errorf("%w: %s (db=%s file=%s)", ErrMigrationChecksumMismatch, version, existingChecksum, checksum)
				}
				continue
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return appliedCount, fmt.Errorf("query schema_migrations %s: %w", version, err)
			}

			tx, err := conn.Begin(ctx)
			if err != nil {
				return appliedCount, fmt.Errorf("begin migration tx %s: %w", version, err)
			}
			if _, err := tx.Exec(ctx, upSQL); err != nil {
				_ = tx.Rollback(context.Background())
				return appliedCount, fmt.Errorf("apply migration %s: %w", version, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`, version, checksum); err != nil {
				_ = tx.Rollback(context.Background())
				return appliedCount, fmt.Errorf("record migration %s: %w", version, err)
			}
			if err := tx.Commit(ctx); err != nil {
				return appliedCount, fmt.Errorf("commit migration %s: %w", version, err)
			}
			appliedCount++
		}
	}
	return appliedCount, nil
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
