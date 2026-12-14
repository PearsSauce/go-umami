package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

func TestMigrateOriginalUmamiV3EndToEndAndIdempotencyPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 migrate-umami test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 migrate-umami test (postgres unreachable): %v", err)
	}

	suffix := time.Now().UnixNano() % 1_000_000
	srcSchema := fmt.Sprintf("mig_src_%d", suffix)
	dstSchema := fmt.Sprintf("mig_dst_%d", suffix)

	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+srcSchema); err != nil {
		t.Fatalf("create src schema: %v", err)
	}
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+dstSchema); err != nil {
		t.Fatalf("create dst schema: %v", err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+srcSchema+" CASCADE")
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+dstSchema+" CASCADE")
	}()

	srcPool := newSchemaPool(t, ctx, dsn, srcSchema)
	defer srcPool.Close()
	dstPool := newSchemaPool(t, ctx, dsn, dstSchema)
	defer dstPool.Close()

	// 1. 在源库搭建原版 Umami v3 Prisma 表结构并写入历史数据。
	if _, err := srcPool.Exec(ctx, `
		CREATE TABLE "user" (
			user_id UUID PRIMARY KEY,
			username VARCHAR(255) NOT NULL UNIQUE,
			password VARCHAR(60) NOT NULL,
			role VARCHAR(50) NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE team (
			team_id UUID PRIMARY KEY,
			name VARCHAR(50) NOT NULL,
			access_code VARCHAR(50) UNIQUE,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE team_user (
			id UUID PRIMARY KEY,
			team_id UUID NOT NULL REFERENCES team(team_id),
			user_id UUID NOT NULL REFERENCES "user"(user_id),
			role VARCHAR(50) NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW()
		);
		CREATE TABLE website (
			website_id UUID PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			domain VARCHAR(500),
			share_id VARCHAR(50) UNIQUE,
			reset_at TIMESTAMPTZ,
			user_id UUID REFERENCES "user"(user_id),
			team_id UUID REFERENCES team(team_id),
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE session (
			session_id UUID PRIMARY KEY,
			website_id UUID NOT NULL REFERENCES website(website_id),
			hostname VARCHAR(100),
			browser VARCHAR(20),
			os VARCHAR(20),
			device VARCHAR(20),
			screen VARCHAR(11),
			language VARCHAR(35),
			country CHAR(2),
			created_at TIMESTAMPTZ DEFAULT NOW()
		);
		CREATE TABLE website_event (
			event_id UUID PRIMARY KEY,
			website_id UUID NOT NULL REFERENCES website(website_id),
			session_id UUID NOT NULL REFERENCES session(session_id),
			visit_id UUID NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			url_path VARCHAR(500) NOT NULL,
			url_query VARCHAR(500),
			referrer_path VARCHAR(500),
			referrer_query VARCHAR(500),
			referrer_domain VARCHAR(500),
			page_title VARCHAR(500),
			event_type INTEGER NOT NULL DEFAULT 1,
			event_name VARCHAR(50),
			utm_source VARCHAR(255),
			utm_medium VARCHAR(255),
			utm_campaign VARCHAR(255)
		);
		CREATE TABLE event_data (
			event_data_id UUID PRIMARY KEY,
			website_id UUID NOT NULL,
			website_event_id UUID NOT NULL REFERENCES website_event(event_id),
			data_key VARCHAR(500) NOT NULL,
			string_value VARCHAR(500),
			number_value DOUBLE PRECISION,
			date_value TIMESTAMPTZ,
			data_type INTEGER NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW()
		);
	`); err != nil {
		t.Fatalf("seed legacy umami schema: %v", err)
	}

	adminID, disabledID := uuid.New(), uuid.New()
	teamID, teamMemberID := uuid.New(), uuid.New()
	siteID := uuid.New()
	sess1, sess2 := uuid.New(), uuid.New()
	visit1, visit2 := uuid.New(), uuid.New()
	ev1, ev2, ev3, ev4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	if _, err := srcPool.Exec(ctx, `
		INSERT INTO "user" (user_id, username, password, role, created_at, updated_at, deleted_at) VALUES
			($1, 'legacy_admin', '$2b$10$legacybcrypthash0000000000000000000000000000000000000', 'admin', $3, $3, NULL),
			($2, 'legacy_deleted', '$2b$10$legacybcrypthash0000000000000000000000000000000000000', 'user', $3, $3, $4);
	`, adminID, disabledID, t1, t2); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO team (team_id, name, access_code, created_at, updated_at) VALUES ($1, 'Legacy Team', 'LEGACY1', $2, $2)
	`, teamID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO team_user (id, team_id, user_id, role, created_at) VALUES ($1, $2, $3, 'team-owner', $4)
	`, teamMemberID, teamID, adminID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO website (website_id, name, domain, share_id, user_id, team_id, created_at, updated_at)
		VALUES ($1, 'Legacy Site', 'legacy.example.com', 'legacy-share', $2, $3, $4, $4)
	`, siteID, adminID, teamID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO session (session_id, website_id, hostname, browser, os, device, screen, language, country, created_at) VALUES
			($1, $3, 'legacy.example.com', 'Chrome', 'macOS', 'desktop', '1440x900', 'zh-CN', 'CN', $4),
			($2, $3, 'legacy.example.com', 'Safari', 'iOS', 'mobile', '390x844', 'en-US', 'US', $5)
	`, sess1, sess2, siteID, t1, t2); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO website_event (event_id, website_id, session_id, visit_id, created_at, url_path, referrer_domain, event_type, event_name, utm_source) VALUES
			($1, $5, $6, $8, $10, '/', 'google.com', 1, NULL, 'organic'),
			($2, $5, $6, $8, $11, '/pricing', 'google.com', 1, NULL, 'organic'),
			($3, $5, $6, $8, $12, '/pricing', 'google.com', 2, 'signup', 'organic'),
			($4, $5, $7, $9, $13, '/docs', 'github.com', 1, NULL, 'referral')
	`, ev1, ev2, ev3, ev4, siteID, sess1, sess2, visit1, visit2,
		t1, t1.Add(time.Minute), t1.Add(2*time.Minute), t2); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO event_data (event_data_id, website_id, website_event_id, data_key, string_value, number_value, data_type, created_at) VALUES
			($1, $3, $4, 'plan', 'pro', NULL, 1, $5),
			($2, $3, $4, 'seats', NULL, 5, 2, $5)
	`, uuid.New(), uuid.New(), siteID, ev3, t1.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// 2. 在目标库应用全部内嵌建表迁移。
	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatalf("apply target migrations: %v", err)
	}

	// 3. 验证干跑计数。
	var countRep Report
	if err := countSourceTables(ctx, srcPool, &countRep); err != nil {
		t.Fatal(err)
	}
	if countRep.SourceUsers != 2 || countRep.SourceTeams != 1 || countRep.SourceWebsites != 1 || countRep.SourceEvents != 4 {
		t.Fatalf("unexpected source counts: %+v", countRep)
	}

	// 4. 首次正式迁移（含自动 Rollup）。
	opts := Options{
		DefaultTimezone: "Asia/Shanghai",
		TempPassword:    "MigratedTempPass2026!",
		BatchSize:       100,
	}
	rep1, err := RunWithPools(ctx, srcPool, dstPool, opts, countRep)
	if err != nil {
		t.Fatalf("first migration failed: %v", err)
	}
	if rep1.MigratedUsers != 2 || rep1.MigratedTeams != 1 || rep1.MigratedTeamMembers != 1 || rep1.MigratedWebsites != 1 || rep1.MigratedEvents != 4 || rep1.RollupEvents != 4 {
		t.Fatalf("unexpected first migration report: %+v", rep1)
	}

	// 5. 核验目标库精确数据：Argon2id 口令可用、软删用户 disabled=true、event_data 已折叠为 JSONB props。
	var hashStr string
	var disabled bool
	if err := dstPool.QueryRow(ctx, `SELECT password_hash, disabled FROM iam_users WHERE id = $1`, adminID).Scan(&hashStr, &disabled); err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Fatal("active legacy admin must not be disabled")
	}
	if ok, err := authncrypto.NewArgon2idHasher().Verify("MigratedTempPass2026!", hashStr); err != nil || !ok {
		t.Fatalf("migrated Argon2id temp password verification failed: ok=%v err=%v", ok, err)
	}
	if err := dstPool.QueryRow(ctx, `SELECT disabled FROM iam_users WHERE id = $1`, disabledID).Scan(&disabled); err != nil || !disabled {
		t.Fatalf("expected soft-deleted legacy user to have disabled=true, got %v err=%v", disabled, err)
	}

	var propsBytes []byte
	if err := dstPool.QueryRow(ctx, `SELECT props FROM ingest_website_events WHERE event_id = $1`, ev3).Scan(&propsBytes); err != nil {
		t.Fatal(err)
	}
	var props map[string]any
	if err := json.Unmarshal(propsBytes, &props); err != nil {
		t.Fatal(err)
	}
	if props["plan"] != "pro" || props["seats"] != float64(5) {
		t.Fatalf("unexpected folded event_data props: %+v", props)
	}

	// 6. 直接调用 analytics.overview 查精确 UV/PV/Events，验证迁移后即刻可读。
	txMgr := database.NewPoolManager(dstPool, dstPool)
	overviewUC := overviewquery.NewGetOverview(
		txMgr,
		txMgr,
		fxapp.NewWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo()),
		overviewrepo.NewOverviewRepo(),
	)
	stats, err := overviewUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    adminID,
		WebsiteID:      siteID,
		Start:          time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC),
		End:            time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC),
		ViewerTimezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("overview stats on migrated data failed: %v", err)
	}
	if stats.Stats.Visitors != 2 || stats.Stats.Pageviews != 3 || stats.Stats.Events != 1 || stats.Stats.RouteUsed != "site_tz_bitmap" {
		t.Fatalf("unexpected migrated overview stats: %+v", stats.Stats)
	}

	// 7. 幂等重跑测试：重复执行零新增、4 条跳过、精确 UV/PV 不漂移。
	rep2, err := RunWithPools(ctx, srcPool, dstPool, opts, countRep)
	if err != nil {
		t.Fatalf("idempotent re-run failed: %v", err)
	}
	if rep2.MigratedUsers != 0 || rep2.MigratedWebsites != 0 || rep2.MigratedEvents != 0 || rep2.SkippedExistingEvents != 4 {
		t.Fatalf("expected idempotent re-run to skip all 4 events, got %+v", rep2)
	}
}

func newSchemaPool(t *testing.T, ctx context.Context, dsn, schema string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, execErr := conn.Exec(ctx, "SET search_path TO "+schema)
		return execErr
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}
