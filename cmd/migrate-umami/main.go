package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata"
)

func main() {
	var opts Options
	flag.StringVar(&opts.SourceDSN, "source-dsn", os.Getenv("SOURCE_DATABASE_URL"), "原版 Umami v2/v3 PostgreSQL 连接串（也可通过 SOURCE_DATABASE_URL 提供）")
	flag.StringVar(&opts.TargetDSN, "target-dsn", os.Getenv("TARGET_DATABASE_URL"), "目标 Umami Go PostgreSQL 18 / TimescaleDB 连接串（也可通过 TARGET_DATABASE_URL 提供）")
	flag.StringVar(&opts.DefaultTimezone, "default-tz", "UTC", "为迁移站点设置的默认主报表 IANA 时区（例如 Asia/Shanghai）")
	flag.StringVar(&opts.TempPassword, "temp-password", "", "为原版 bcrypt 用户设置的临时 Argon2id 口令（留空则生成不可猜随机占位散列）")
	flag.IntVar(&opts.BatchSize, "batch-size", 2000, "每批流式迁移的事件条数（100..20000）")
	flag.BoolVar(&opts.ApplySchema, "apply-schema", true, "迁移前在目标库自动执行全部内嵌建表迁移")
	flag.BoolVar(&opts.DryRun, "dry-run", false, "仅统计源库待迁移记录数量，不向目标库执行任何写入")
	flag.BoolVar(&opts.SkipRollup, "skip-rollup", false, "跳过迁移后的 analytics.rollup 精确位图汇总推进")
	flag.Parse()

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
