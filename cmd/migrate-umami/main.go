package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
)

func main() {
	// 进度日志固定输出至 stderr，保持 stdout 为纯净 JSON 报告便于脚本解析。
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	var (
		opts           Options
		websiteIDsFlag string
		sinceFlag      string
		untilFlag      string
	)
	flag.StringVar(&opts.SourceDSN, "source-dsn", os.Getenv("SOURCE_DATABASE_URL"), "原版 Umami v2/v3 在线源库连接串（支持 PostgreSQL 与 MySQL/MariaDB，也可通过 SOURCE_DATABASE_URL 提供）")
	flag.StringVar(&opts.SourceSQL, "source-sql", os.Getenv("SOURCE_SQL_FILE"), "原版 Umami 离线备份文件路径（支持 pg_dump 纯文本/PGDMP 自定义归档与 mysqldump 导出的 .sql/.dump/.sql.gz，与 --source-dsn 二选一）")
	flag.StringVar(&opts.SourceType, "source-type", "auto", "在线源库类型：auto（按连接串自动识别）、postgres 或 mysql")
	flag.StringVar(&opts.TargetDSN, "target-dsn", os.Getenv("TARGET_DATABASE_URL"), "目标 Umami Go PostgreSQL 18 / TimescaleDB 连接串（也可通过 TARGET_DATABASE_URL 提供）")
	flag.StringVar(&opts.DefaultTimezone, "default-tz", "UTC", "为迁移站点设置的默认主报表 IANA 时区（例如 Asia/Shanghai）")
	flag.StringVar(&opts.TempPassword, "temp-password", "", "为原版 bcrypt 用户设置的临时 Argon2id 口令（留空则生成不可猜随机占位散列）")
	flag.BoolVar(&opts.MergeUsers, "merge-users", true, "源库用户名与目标库已有账号重名时自动复用目标账号 ID（保留目标密码与青桔通行证绑定）")
	flag.StringVar(&opts.OwnerUsername, "owner-username", "", "可选将全部迁移站点与资产统一归属至目标库指定用户名（不为空时优先级高于按源用户映射）")
	flag.StringVar(&websiteIDsFlag, "website-ids", "", "可选逗号分隔的站点 UUID 清单，仅迁移指定站点及其事件")
	flag.StringVar(&sinceFlag, "since", "", "可选起始时间（RFC3339 或 YYYY-MM-DD，UTC 含边界）")
	flag.StringVar(&untilFlag, "until", "", "可选截止时间（RFC3339 或 YYYY-MM-DD，UTC 含边界）")
	flag.StringVar(&opts.CheckpointFile, "checkpoint-file", "", "可选本地断点续传文件路径（JSON），中断重跑时从上次已落库位点续传")
	flag.IntVar(&opts.BatchSize, "batch-size", 2000, "每批流式迁移的事件条数（100..20000）")
	flag.BoolVar(&opts.ApplySchema, "apply-schema", true, "迁移前在目标库自动执行全部内嵌建表迁移")
	flag.BoolVar(&opts.DryRun, "dry-run", false, "仅探测源库结构并统计待迁移记录数量，不向目标库执行任何写入")
	flag.BoolVar(&opts.SkipRollup, "skip-rollup", false, "跳过迁移后的 analytics.rollup 精确位图汇总推进")
	flag.BoolVar(&opts.Verify, "verify", true, "迁移完成后按站点比对源/目标 PV、自定义事件与去重会话数并输出对账结论")
	flag.Parse()

	if strings.TrimSpace(websiteIDsFlag) != "" {
		ids, err := parseUUIDListFlag(websiteIDsFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid --website-ids: %v\n", err)
			os.Exit(1)
		}
		opts.WebsiteIDs = ids
	}
	if strings.TrimSpace(sinceFlag) != "" {
		ts, err := parseTimeFlag(sinceFlag, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid --since: %v\n", err)
			os.Exit(1)
		}
		opts.Since = &ts
	}
	if strings.TrimSpace(untilFlag) != "" {
		ts, err := parseTimeFlag(untilFlag, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid --until: %v\n", err)
			os.Exit(1)
		}
		opts.Until = &ts
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	report, err := Run(ctx, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "umami-migrate failed: %v\n", err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		fmt.Fprintf(os.Stderr, "encode report failed: %v\n", err)
		os.Exit(1)
	}
}

func parseUUIDListFlag(raw string) ([]uuid.UUID, error) {
	seen := make(map[uuid.UUID]bool)
	var out []uuid.UUID
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		id, err := uuid.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("parse uuid %q: %w", trimmed, err)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func parseTimeFlag(raw string, endOfDay bool) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", trimmed); err == nil {
		if endOfDay {
			return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 999999000, time.UTC), nil
		}
		return d.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 or YYYY-MM-DD, got %q", raw)
}
