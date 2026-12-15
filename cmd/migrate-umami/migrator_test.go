package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	mysqldriver "github.com/go-sql-driver/mysql"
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

func TestDialectDetectionAndMySQLDSNNormalization(t *testing.T) {
	cases := []struct {
		srcType string
		dsn     string
		want    string
	}{
		{"auto", "postgres://user:pass@localhost:5432/umami", DialectPostgres},
		{"auto", "postgresql://user:pass@db/umami?sslmode=disable", DialectPostgres},
		{"auto", "mysql://root:p%40ss@127.0.0.1:3306/umami?ssl-mode=REQUIRED", DialectMySQL},
		{"auto", "mariadb://umami:secret@db.internal/umami", DialectMySQL},
		{"auto", "umami:secret@tcp(127.0.0.1:3306)/umami", DialectMySQL},
		{"mysql", "umami:secret@tcp(127.0.0.1:3306)/umami", DialectMySQL},
		{"pg", "host=localhost dbname=umami", DialectPostgres},
	}
	for _, tc := range cases {
		got, err := detectDialect(tc.srcType, tc.dsn)
		if err != nil {
			t.Fatalf("detectDialect(%q, %q) err: %v", tc.srcType, tc.dsn, err)
		}
		if got != tc.want {
			t.Fatalf("detectDialect(%q, %q) = %q, want %q", tc.srcType, tc.dsn, got, tc.want)
		}
	}

	norm, err := normalizeMySQLDSN("mysql://umami:p%40ss%2F1@db.local:3307/umami_v3?ssl-mode=REQUIRED")
	if err != nil {
		t.Fatalf("normalizeMySQLDSN url: %v", err)
	}
	parsedCfg, err := mysqldriver.ParseDSN(norm)
	if err != nil {
		t.Fatalf("ParseDSN(norm): %v", err)
	}
	if parsedCfg.User != "umami" || parsedCfg.Passwd != "p@ss/1" ||
		parsedCfg.Addr != "db.local:3307" || parsedCfg.DBName != "umami_v3" ||
		!parsedCfg.ParseTime || parsedCfg.Loc != time.UTC ||
		parsedCfg.TLSConfig != "true" || !strings.Contains(norm, "charset=utf8mb4") {
		t.Fatalf("unexpected parsed mysql url cfg: %+v raw=%s", parsedCfg, norm)
	}

	nativeNorm, err := normalizeMySQLDSN("root:secret@tcp(127.0.0.1:3306)/umami")
	if err != nil {
		t.Fatalf("normalizeMySQLDSN native: %v", err)
	}
	parsedNative, err := mysqldriver.ParseDSN(nativeNorm)
	if err != nil {
		t.Fatalf("ParseDSN(nativeNorm): %v", err)
	}
	if !parsedNative.ParseTime || parsedNative.Loc != time.UTC || !strings.Contains(nativeNorm, "charset=utf8mb4") {
		t.Fatalf("expected parseTime, UTC loc and utf8mb4 on native mysql dsn, got %+v raw=%s", parsedNative, nativeNorm)
	}
}

func TestClampUTF8AndCheckpointRoundTrip(t *testing.T) {
	// 600 个三字节中文字符（1800 字节）截断至 500 字符后仍为合法 UTF-8。
	longTitle := strings.Repeat("青桔分析", 150) + "\x00结尾"
	clamped := clampUTF8(longTitle, 500)
	if !utf8.ValidString(clamped) {
		t.Fatal("clampUTF8 produced invalid UTF-8")
	}
	if utf8.RuneCountInString(clamped) != 500 {
		t.Fatalf("expected 500 runes, got %d", utf8.RuneCountInString(clamped))
	}
	if strings.ContainsRune(clamped, '\x00') {
		t.Fatal("clampUTF8 must strip NUL bytes")
	}

	cpPath := filepath.Join(t.TempDir(), "state", "umami.checkpoint.json")
	wantID := uuid.New()
	wantTime := time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC)
	if err := saveCheckpointAtomic(cpPath, Checkpoint{
		SourceDialect:  DialectMySQL,
		CursorTime:     wantTime,
		CursorID:       wantID,
		MigratedEvents: 1234,
		SkippedEvents:  5,
	}); err != nil {
		t.Fatalf("saveCheckpointAtomic: %v", err)
	}
	got, ok, err := loadCheckpoint(cpPath)
	if err != nil || !ok {
		t.Fatalf("loadCheckpoint: ok=%v err=%v", ok, err)
	}
	if got.SourceDialect != DialectMySQL || got.CursorID != wantID || !got.CursorTime.Equal(wantTime) || got.MigratedEvents != 1234 {
		t.Fatalf("checkpoint mismatch: %+v", got)
	}
}

func TestMigrateOriginalUmamiV3WithMergeAssetsGeoCheckpointVerifyPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 migrate-umami v3 test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 migrate-umami v3 test (postgres unreachable): %v", err)
	}

	suffix := time.Now().UnixNano() % 1_000_000
	srcSchema := fmt.Sprintf("mig_v3_src_%d", suffix)
	dstSchema := fmt.Sprintf("mig_v3_dst_%d", suffix)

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

	// 1. 构造完整原版 Umami v3 源库表结构（含 display_name、region、city、event.hostname、link、pixel、segment、board）。
	if _, err := srcPool.Exec(ctx, `
		CREATE TABLE "user" (
			user_id UUID PRIMARY KEY,
			username VARCHAR(255) NOT NULL UNIQUE,
			display_name VARCHAR(255),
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
			browser VARCHAR(20),
			os VARCHAR(20),
			device VARCHAR(20),
			screen VARCHAR(11),
			language VARCHAR(35),
			country CHAR(2),
			region VARCHAR(50),
			city VARCHAR(50),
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
			page_title TEXT,
			hostname VARCHAR(100),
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
		CREATE TABLE link (
			link_id UUID PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			url VARCHAR(500) NOT NULL,
			slug VARCHAR(100) NOT NULL UNIQUE,
			user_id UUID REFERENCES "user"(user_id),
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE pixel (
			pixel_id UUID PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			slug VARCHAR(100) NOT NULL UNIQUE,
			user_id UUID REFERENCES "user"(user_id),
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW(),
			deleted_at TIMESTAMPTZ
		);
		CREATE TABLE segment (
			segment_id UUID PRIMARY KEY,
			website_id UUID NOT NULL REFERENCES website(website_id),
			type VARCHAR(50) NOT NULL,
			name VARCHAR(100) NOT NULL,
			parameters JSONB NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW()
		);
		CREATE TABLE board (
			board_id UUID PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			description VARCHAR(500),
			user_id UUID REFERENCES "user"(user_id),
			parameters JSONB,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW()
		);
	`); err != nil {
		t.Fatalf("seed umami v3 schema: %v", err)
	}

	// 2. 在目标库先初始化内嵌迁移并预置一个已绑定青桔通行证的既有 admin（不同 UUID！验证重名无损合并）。
	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatalf("apply target migrations: %v", err)
	}
	targetAdminID := uuid.New()
	targetAdminPassHash, err := authncrypto.NewArgon2idHasher().Hash("ExistingAdminKeep2026!")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dstPool.Exec(ctx, `
		INSERT INTO iam_users (id, username, password_hash, role, disabled, display_name, email, email_verified)
		VALUES ($1, 'admin', $2, 'admin', FALSE, '青桔#0001', 'keep@example.com', TRUE)
	`, targetAdminID, targetAdminPassHash); err != nil {
		t.Fatalf("seed existing target admin: %v", err)
	}

	// 3. 写入源库历史数据（源库同样存在名为 admin 的账号，但 UUID 不同；事件含超 500 字符中文标题与省市字段）。
	srcAdminID, srcAnalystID, srcDisabledID := uuid.New(), uuid.New(), uuid.New()
	teamID, teamMemberID := uuid.New(), uuid.New()
	siteID := uuid.New()
	linkID, pixelID, segID, boardID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sess1, sess2 := uuid.New(), uuid.New()
	visit1, visit2 := uuid.New(), uuid.New()
	ev1, ev2, ev3, ev4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	t1 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	longChineseTitle := strings.Repeat("青桔数据统计看板标题", 70) // 630 runes / 1890 bytes

	if _, err := srcPool.Exec(ctx, `
		INSERT INTO "user" (user_id, username, display_name, password, role, created_at, updated_at, deleted_at) VALUES
			($1, 'admin', '原版管理员', '$2b$10$legacybcrypthash0000000000000000000000000000000000000', 'admin', $4, $4, NULL),
			($2, 'analyst_v3', '分析师小李', '$2b$10$legacybcrypthash0000000000000000000000000000000000000', 'user', $4, $4, NULL),
			($3, 'deleted_v3', '已删成员', '$2b$10$legacybcrypthash0000000000000000000000000000000000000', 'user', $4, $4, $5);
	`, srcAdminID, srcAnalystID, srcDisabledID, t1, t2); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO team (team_id, name, access_code, created_at, updated_at) VALUES ($1, 'Legacy Team', 'LEGACY1', $2, $2)`, teamID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO team_user (id, team_id, user_id, role, created_at) VALUES ($1, $2, $3, 'team-owner', $4)`, teamMemberID, teamID, srcAdminID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO website (website_id, name, domain, share_id, user_id, team_id, created_at, updated_at)
		VALUES ($1, 'Legacy V3 Site', 'v3.example.com', 'legacy-share', $2, $3, $4, $4)
	`, siteID, srcAdminID, teamID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO link (link_id, name, url, slug, user_id, created_at, updated_at) VALUES ($1, '官网短链', 'https://v3.example.com/promo', 'promo2026', $2, $3, $3)`, linkID, srcAdminID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO pixel (pixel_id, name, slug, user_id, created_at, updated_at) VALUES ($1, '邮件打开像素', 'edm2026', $2, $3, $3)`, pixelID, srcAdminID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO segment (segment_id, website_id, type, name, parameters, created_at, updated_at) VALUES ($1, $2, 'segment', '国内访客', '{"filters":[{"column":"country","op":"eq","value":"CN"}]}'::jsonb, $3, $3)`, segID, siteID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO board (board_id, name, description, user_id, parameters, created_at, updated_at) VALUES ($1, '经营总览看板', '核心渠道对比', $2, '[{"id":"w1","type":"kpi"}]'::jsonb, $3, $3)`, boardID, srcAdminID, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO session (session_id, website_id, browser, os, device, screen, language, country, region, city, created_at) VALUES
			($1, $3, 'Chrome', 'macOS', 'desktop', '1440x900', 'zh-CN', 'CN', '浙江', '杭州', $4),
			($2, $3, 'Safari', 'iOS', 'mobile', '390x844', 'en-US', 'US', 'California', 'San Francisco', $5)
	`, sess1, sess2, siteID, t1, t2); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO website_event (event_id, website_id, session_id, visit_id, created_at, url_path, page_title, hostname, referrer_domain, event_type, event_name, utm_source) VALUES
			($1, $5, $6, $8, $10, '/', $14, 'v3.example.com', 'google.com', 1, NULL, 'organic'),
			($2, $5, $6, $8, $11, '/pricing', 'Pricing', 'v3.example.com', 'google.com', 1, NULL, 'organic'),
			($3, $5, $6, $8, $12, '/pricing', 'Pricing', 'v3.example.com', 'google.com', 2, 'signup', 'organic'),
			($4, $5, $7, $9, $13, '/docs', 'Docs', 'v3.example.com', 'github.com', 1, NULL, 'referral')
	`, ev1, ev2, ev3, ev4, siteID, sess1, sess2, visit1, visit2,
		t1, t1.Add(time.Minute), t1.Add(2*time.Minute), t2, longChineseTitle); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `
		INSERT INTO event_data (event_data_id, website_id, website_event_id, data_key, string_value, number_value, data_type, created_at) VALUES
			($1, $3, $4, 'plan', 'pro', NULL, 1, $5),
			($2, $3, $4, 'seats', NULL, 5, 2, $5)
	`, uuid.New(), uuid.New(), siteID, ev3, t1.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	cpPath := filepath.Join(t.TempDir(), "v3.checkpoint.json")
	opts := Options{
		DefaultTimezone: "Asia/Shanghai",
		TempPassword:    "MigratedTempPass2026!",
		MergeUsers:      true,
		CheckpointFile:  cpPath,
		BatchSize:       100,
		Verify:          true,
	}

	rep1, err := RunWithPools(ctx, srcPool, dstPool, opts, Report{})
	if err != nil {
		t.Fatalf("first v3 migration failed: %v", err)
	}
	if rep1.SourceSchema.DetectedVersion != "umami-v3" || rep1.SourceSchema.HasRegionColumn != "session.region" {
		t.Fatalf("unexpected detected v3 schema: %+v", rep1.SourceSchema)
	}
	if rep1.MergedUsers != 1 || rep1.MigratedUsers != 2 || rep1.MigratedTeams != 1 || rep1.MigratedTeamMembers != 1 ||
		rep1.MigratedWebsites != 1 || rep1.MigratedLinks != 1 || rep1.MigratedPixels != 1 ||
		rep1.MigratedSegments != 1 || rep1.MigratedBoards != 1 || rep1.MigratedEvents != 4 || rep1.RollupEvents != 4 {
		t.Fatalf("unexpected v3 migration counts: %+v", rep1)
	}
	if !rep1.VerifyExecuted || !rep1.VerifyPassed || len(rep1.Verification) != 1 || !rep1.Verification[0].ExactMatch {
		t.Fatalf("expected post-migration verification to pass, got %+v", rep1.Verification)
	}

	// 4. 核验既有 admin 未被覆盖且全部站点/团队成员/短链外键已重写至 targetAdminID。
	var keptHash, keptDisplay string
	if err := dstPool.QueryRow(ctx, `SELECT password_hash, display_name FROM iam_users WHERE id = $1`, targetAdminID).Scan(&keptHash, &keptDisplay); err != nil {
		t.Fatal(err)
	}
	if keptHash != targetAdminPassHash || keptDisplay != "青桔#0001" {
		t.Fatalf("existing target admin must remain untouched on merge, got display=%q", keptDisplay)
	}
	var siteOwner uuid.UUID
	if err := dstPool.QueryRow(ctx, `SELECT user_id FROM workspace_websites WHERE id = $1`, siteID).Scan(&siteOwner); err != nil {
		t.Fatal(err)
	}
	if siteOwner != targetAdminID {
		t.Fatalf("expected website owner remapped to targetAdminID %s, got %s", targetAdminID, siteOwner)
	}
	var analystDisplay string
	if err := dstPool.QueryRow(ctx, `SELECT display_name FROM iam_users WHERE id = $1`, srcAnalystID).Scan(&analystDisplay); err != nil {
		t.Fatal(err)
	}
	if analystDisplay != "分析师小李" {
		t.Fatalf("expected v3 user display_name synced, got %q", analystDisplay)
	}

	// 5. 核验省市地理字段、超长中文标题安全截断与 event_data 折叠。
	var gotRegion, gotCity, gotTitle, gotHost string
	if err := dstPool.QueryRow(ctx, `SELECT region, city, page_title, hostname FROM ingest_website_events WHERE event_id = $1`, ev1).Scan(&gotRegion, &gotCity, &gotTitle, &gotHost); err != nil {
		t.Fatal(err)
	}
	if gotRegion != "浙江" || gotCity != "杭州" || gotHost != "v3.example.com" || !utf8.ValidString(gotTitle) || utf8.RuneCountInString(gotTitle) != 500 {
		t.Fatalf("unexpected geo/title/host on ev1: region=%q city=%q host=%q runes=%d", gotRegion, gotCity, gotHost, utf8.RuneCountInString(gotTitle))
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

	// 6. 直接用 targetAdminID 调用 analytics.overview 验证迁移后即刻精确可读。
	txMgr := database.NewPoolManager(dstPool, dstPool)
	overviewUC := overviewquery.NewGetOverview(
		txMgr,
		txMgr,
		fxapp.NewWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo()),
		overviewrepo.NewOverviewRepo(),
	)
	stats, err := overviewUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    targetAdminID,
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

	// 7. 断点续传与幂等重跑验证：带 checkpoint 文件重跑时 resumed=true 且零重复写入。
	rep2, err := RunWithPools(ctx, srcPool, dstPool, opts, Report{})
	if err != nil {
		t.Fatalf("checkpoint resume re-run failed: %v", err)
	}
	if !rep2.ResumedFromCheckpoint || rep2.MigratedEvents != 0 || !rep2.VerifyPassed {
		t.Fatalf("expected clean checkpoint resume with zero new events, got %+v", rep2)
	}
}

func TestMigrateLegacyUmamiV2SchemaProbePG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 legacy v2 test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 legacy v2 test (postgres unreachable): %v", err)
	}

	suffix := (time.Now().UnixNano() + 77) % 1_000_000
	srcSchema := fmt.Sprintf("mig_v2_src_%d", suffix)
	dstSchema := fmt.Sprintf("mig_v2_dst_%d", suffix)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+srcSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+dstSchema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+srcSchema+" CASCADE")
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+dstSchema+" CASCADE")
	}()

	srcPool := newSchemaPool(t, ctx, dsn, srcSchema)
	defer srcPool.Close()
	dstPool := newSchemaPool(t, ctx, dsn, dstSchema)
	defer dstPool.Close()

	// 模拟早期 Umami v2.9 精简表结构：无 visit_id、无 utm_*、无 display_name、无 link/pixel/segment/board，省字段为 subdivision1、hostname 在 session 表。
	if _, err := srcPool.Exec(ctx, `
		CREATE TABLE "user" (
			user_id UUID PRIMARY KEY,
			username VARCHAR(255) NOT NULL UNIQUE,
			password VARCHAR(60) NOT NULL,
			role VARCHAR(50) NOT NULL,
			created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW()
		);
		CREATE TABLE website (
			website_id UUID PRIMARY KEY,
			name VARCHAR(100) NOT NULL,
			domain VARCHAR(500),
			share_id VARCHAR(50),
			user_id UUID REFERENCES "user"(user_id),
			created_at TIMESTAMPTZ DEFAULT NOW()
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
			subdivision1 VARCHAR(20),
			city VARCHAR(50),
			created_at TIMESTAMPTZ DEFAULT NOW()
		);
		CREATE TABLE website_event (
			event_id UUID PRIMARY KEY,
			website_id UUID NOT NULL REFERENCES website(website_id),
			session_id UUID NOT NULL REFERENCES session(session_id),
			created_at TIMESTAMPTZ NOT NULL,
			url_path VARCHAR(500) NOT NULL,
			url_query VARCHAR(500),
			referrer_path VARCHAR(500),
			referrer_query VARCHAR(500),
			referrer_domain VARCHAR(500),
			page_title VARCHAR(500),
			event_type INTEGER NOT NULL DEFAULT 1,
			event_name VARCHAR(50)
		);
	`); err != nil {
		t.Fatalf("seed legacy v2 schema: %v", err)
	}

	uID, siteID, sessID, evID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ts := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	if _, err := srcPool.Exec(ctx, `INSERT INTO "user" (user_id, username, password, role, created_at) VALUES ($1, 'v2_owner', '$2b$10$xxx', 'admin', $2)`, uID, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO website (website_id, name, domain, user_id, created_at) VALUES ($1, 'Old V2 Blog', 'blog.v2.local', $2, $3)`, siteID, uID, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO session (session_id, website_id, hostname, browser, os, device, country, subdivision1, city, created_at) VALUES ($1, $2, 'blog.v2.local', 'firefox', 'Linux', 'desktop', 'CN', 'CN-SH', '上海', $3)`, sessID, siteID, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO website_event (event_id, website_id, session_id, created_at, url_path, page_title, event_type) VALUES ($1, $2, $3, $4, '/hello', 'Old Post', 1)`, evID, siteID, sessID, ts); err != nil {
		t.Fatal(err)
	}

	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatal(err)
	}

	rep, err := RunWithPools(ctx, srcPool, dstPool, Options{
		DefaultTimezone: "Asia/Shanghai",
		MergeUsers:      true,
		Verify:          true,
	}, Report{})
	if err != nil {
		t.Fatalf("legacy v2 migration failed: %v", err)
	}
	if rep.SourceSchema.DetectedVersion != "umami-v2-legacy" ||
		rep.SourceSchema.HasVisitID ||
		rep.SourceSchema.HasRegionColumn != "session.subdivision1" ||
		rep.MigratedEvents != 1 || !rep.VerifyPassed {
		t.Fatalf("unexpected legacy v2 migration report: %+v", rep)
	}

	var gotRegion, gotCity, gotHost string
	if err := dstPool.QueryRow(ctx, `SELECT region, city, hostname FROM ingest_website_events WHERE event_id = $1`, evID).Scan(&gotRegion, &gotCity, &gotHost); err != nil {
		t.Fatal(err)
	}
	if gotRegion != "CN-SH" || gotCity != "上海" || gotHost != "blog.v2.local" {
		t.Fatalf("expected v2 subdivision1/city/hostname migrated, got region=%q city=%q host=%q", gotRegion, gotCity, gotHost)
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
