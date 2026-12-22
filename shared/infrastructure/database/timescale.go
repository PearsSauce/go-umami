package database

import (
	"context"
	"fmt"
	"regexp"
	"time"
)

var reSafeSQLIdent = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// DropHypertableChunks 在当前实例启用 TimescaleDB 且目标表属于当前 schema 的超表时，
// 整块回收严格早于 olderThan 的过期分片，避免百万级过期行级 DELETE 触发 WAL 突刺与 Vacuum 抖动。
// 未安装 TimescaleDB 扩展或表为普通堆表时返回 (0, nil)，由调用方平滑回落分批行级删除。
func DropHypertableChunks(ctx context.Context, exec Executor, tableName string, olderThan time.Time) (int64, error) {
	if exec == nil || !reSafeSQLIdent.MatchString(tableName) {
		return 0, nil
	}

	var hasTimescale bool
	if err := exec.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_extension
			WHERE extname = 'timescaledb'
		)
	`).Scan(&hasTimescale); err != nil {
		return 0, fmt.Errorf("check timescaledb extension: %w", err)
	}
	if !hasTimescale {
		return 0, nil
	}

	var isHypertable bool
	if err := exec.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM timescaledb_information.hypertables
			WHERE hypertable_schema = current_schema()
			  AND hypertable_name = $1
		)
	`, tableName).Scan(&isHypertable); err != nil {
		return 0, fmt.Errorf("check hypertable %s: %w", tableName, err)
	}
	if !isHypertable {
		return 0, nil
	}

	var dropped int64
	if err := exec.QueryRow(ctx, `
		SELECT COUNT(*)::bigint
		FROM drop_chunks(format('%I.%I', current_schema(), $1::text)::regclass, older_than => $2::timestamptz)
	`, tableName, olderThan.UTC()).Scan(&dropped); err != nil {
		return 0, fmt.Errorf("drop_chunks on %s: %w", tableName, err)
	}
	return dropped, nil
}

// ExpiredChunkEnd 返回将被整块回收的最晚右边界，以便拥有方在同一事务登记受影响的站点。
// 普通 PostgreSQL 不解析扩展视图。
func ExpiredChunkEnd(ctx context.Context, exec Executor, table string, cutoff time.Time) (*time.Time, error) {
	var installed bool
	if err := exec.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return nil, nil
	}
	var end *time.Time
	err := exec.QueryRow(ctx, `SELECT MAX(range_end) FROM timescaledb_information.chunks
		WHERE hypertable_schema = current_schema() AND hypertable_name = $1 AND range_end <= $2::timestamptz`, table, cutoff.UTC()).Scan(&end)
	return end, err
}
