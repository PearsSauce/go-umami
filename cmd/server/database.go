package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	"umami-go/shared/infrastructure/database"
)

const dbUsage = `Usage: umami-server db check [--require-timescale] [--timeout 1m]
       umami-server db migrate --apply [--timeout 30m]
       umami-server db timescale --apply [--table NAME] [--timeout 30m]
Uses DATABASE_URL. Stop writers and verify a restorable backup before applying changes.`

// 维护命令只打开目标数据库，不启动 HTTP、后台任务、管理员初始化或演示数据写入。
func databaseCommand(args []string, out, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "check" && args[0] != "migrate" && args[0] != "timescale") {
		_, _ = fmt.Fprintln(stderr, dbUsage)
		return 2
	}
	mode := args[0]
	flags := flag.NewFlagSet("db "+mode, flag.ContinueOnError)
	flags.SetOutput(stderr)
	var apply, require bool
	var table string
	timeout := time.Minute
	if mode == "check" {
		flags.BoolVar(&require, "require-timescale", false, "require the extension, all six hypertables and three compression policies")
	} else {
		timeout = 30 * time.Minute
		flags.BoolVar(&apply, "apply", false, "apply changes to the target database")
	}
	if mode == "timescale" {
		flags.Func("table", "repair one target table (default all)", func(value string) error {
			if strings.TrimSpace(value) == "" || table != "" {
				return errors.New("provide one non-empty target table")
			}
			table = value
			return nil
		})
	}
	flags.DurationVar(&timeout, "timeout", timeout, "maximum total runtime")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || timeout <= 0 || (mode != "check" && !apply) {
		_, _ = fmt.Fprintln(stderr, dbUsage)
		return 2
	}
	dsn := os.Getenv("DATABASE_URL")
	if strings.TrimSpace(dsn) == "" {
		_, _ = fmt.Fprintln(stderr, "DATABASE_URL is required")
		return 2
	}
	base, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(base, timeout)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "invalid DATABASE_URL")
		return 2
	}
	cfg.MaxConns, cfg.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "cannot initialize database connection")
		return 1
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "database connection failed, check DATABASE_URL and network access")
		return 1
	}
	seats := fxapp.OrderedSeatMigrations()
	var report database.UpgradeReport
	switch mode {
	case "timescale":
		report, err = database.RepairTimescale(ctx, pool, seats, table)
	case "migrate":
		report, err = database.CheckDatabaseUpgrade(ctx, pool, seats)
		if err == nil {
			err = migrationBlocker(report)
		}
		if err == nil {
			var count int
			count, err = database.RunEmbeddedMigrations(ctx, pool, seats)
			_, _ = fmt.Fprintf(stderr, "applied migrations: %d\n", count)
			if err == nil {
				report, err = database.CheckDatabaseUpgrade(ctx, pool, seats)
				if err == nil {
					err = migrationBlocker(report)
				}
			}
		}
	case "check":
		report, err = database.CheckDatabaseUpgrade(ctx, pool, seats)
		if err == nil && require && report.TimescaleVersion == "" {
			report.Ready = false
			err = errors.New("TimescaleDB required but not installed in this database")
		}
		if err == nil && !report.Ready {
			err = errors.New("database is not ready, review the upgrade report")
		}
	}
	if report.Database != "" {
		if encErr := json.NewEncoder(out).Encode(report); encErr != nil {
			_, _ = fmt.Fprintln(stderr, "cannot write upgrade report")
			return 1
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func migrationBlocker(report database.UpgradeReport) error {
	if report.ReadOnly {
		return errors.New("database is read-only")
	}
	for _, t := range report.Tables {
		if t.Problem != "" {
			return fmt.Errorf("check %s: %s", t.Name, t.Problem)
		}
	}
	return nil
}
