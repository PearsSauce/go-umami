package main

import (
	"bytes"
	"strings"
	"testing"

	"umami-go/shared/infrastructure/database"
)

func TestDatabaseCommandRequiresExplicitApply(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, args := range [][]string{
		nil, {"unknown"}, {"migrate"}, {"timescale"}, {"timescale", "--apply=false"},
		{"check", "--apply"}, {"check", "--timeout", "0s"}, {"migrate", "--apply", "--table", "x"},
		{"timescale", "--apply", "--table="}, {"timescale", "--apply", "--table", " "},
		{"timescale", "--apply", "--table", "x", "--table", "y"}, {"timescale", "--apply", "extra"},
	} {
		var out, stderr bytes.Buffer
		if status := databaseCommand(args, &out, &stderr); status != 2 || out.Len() != 0 ||
			strings.Contains(stderr.String(), "DATABASE_URL is required") {
			t.Errorf("%v should fail before opening database, exit=%d stderr=%q", args, status, stderr.String())
		}
	}
}

func TestDatabaseCommandConnectionErrors(t *testing.T) {
	for _, dsn := range []string{"", "   ", "postgres://secret:secret@localhost:invalid/db"} {
		t.Setenv("DATABASE_URL", dsn)
		var out, stderr bytes.Buffer
		if status := databaseCommand([]string{"check", "--require-timescale"}, &out, &stderr); status != 2 ||
			out.Len() != 0 || !strings.Contains(stderr.String(), "DATABASE_URL") || strings.Contains(stderr.String(), "secret") {
			t.Errorf("unexpected database error response, exit=%d stderr=%q", status, stderr.String())
		}
	}
}

func TestMigrationBlocker(t *testing.T) {
	if migrationBlocker(database.UpgradeReport{ReadOnly: true}) == nil {
		t.Fatal("read-only database accepted")
	}
	report := database.UpgradeReport{Tables: []database.UpgradeTable{{Action: "convert"}}}
	if err := migrationBlocker(report); err != nil {
		t.Fatalf("separate TimescaleDB repair should remain possible: %v", err)
	}
	report.Tables[0].Problem = "missing primary key"
	if migrationBlocker(report) == nil {
		t.Fatal("unexpected table shape accepted")
	}
}
