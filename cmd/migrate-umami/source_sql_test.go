package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	"umami-go/shared/infrastructure/database"
)

func writeGzipFile(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create gzip file: %v", err)
	}
	gw := gzip.NewWriter(f)
	if _, err := gw.Write([]byte(content)); err != nil {
		_ = gw.Close()
		_ = f.Close()
		t.Fatalf("write gzip content: %v", err)
	}
	if err := gw.Close(); err != nil {
		_ = f.Close()
		t.Fatalf("close gzip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
}

func TestSQLDumpDryRunAndFlagValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := Run(ctx, Options{}); err == nil {
		t.Fatal("expected error when neither source-dsn nor source-sql is provided")
	}
	if _, err := Run(ctx, Options{SourceDSN: "postgres://x", SourceSQL: "/tmp/a.sql"}); err == nil {
		t.Fatal("expected error when both source-dsn and source-sql are provided")
	}

	uID, siteID, sessID, evID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sqlText := fmt.Sprintf(`-- PostgreSQL database dump
COPY public."user" (user_id, username, password, role, created_at) FROM stdin;
%s	admin	$2b$10$hash	admin	2026-12-10 08:00:00+00
\.
COPY public.website (website_id, name, domain, user_id, created_at) FROM stdin;
%s	Demo Site	demo.local	%s	2026-12-10 08:00:00+00
\.
COPY public.session (session_id, website_id, browser, os, device, country, region, city, created_at) FROM stdin;
%s	%s	chrome	macOS	desktop	CN	浙江	杭州	2026-12-10 08:05:00+00
\.
COPY public.website_event (event_id, website_id, session_id, created_at, url_path, event_type) FROM stdin;
%s	%s	%s	2026-12-10 08:05:00+00	/	1
\.
`, uID, siteID, uID, sessID, siteID, evID, siteID, sessID)

	gzPath := filepath.Join(t.TempDir(), "dryrun.sql.gz")
	writeGzipFile(t, gzPath, sqlText)

	rep, err := Run(ctx, Options{
		SourceSQL: gzPath,
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("dry-run source-sql failed: %v", err)
	}
	if !rep.DryRun || rep.SourceSchema.Dialect != DialectSQLDumpPG ||
		rep.SourceUsers != 1 || rep.SourceWebsites != 1 || rep.SourceEvents != 1 {
		t.Fatalf("unexpected dry-run report: %+v", rep)
	}
}

func TestSQLDumpParserPGCopyAndGzipPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 sql-dump pg test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 sql-dump pg test (postgres unreachable): %v", err)
	}

	dstSchema := fmt.Sprintf("mig_sql_pg_%d", time.Now().UnixNano()%1_000_000)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+dstSchema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+dstSchema+" CASCADE")
	}()
	dstPool := newSchemaPool(t, ctx, dsn, dstSchema)
	defer dstPool.Close()

	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatal(err)
	}

	// 目标库预先存在已绑定青桔通行证的 admin（不同 UUID）。
	targetAdminID := uuid.New()
	keepHash, err := authncrypto.NewArgon2idHasher().Hash("TargetAdminKeep2026!")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dstPool.Exec(ctx, `
		INSERT INTO iam_users (id, username, password_hash, role, disabled, display_name)
		VALUES ($1, 'admin', $2, 'admin', FALSE, '青桔#0001')
	`, targetAdminID, keepHash); err != nil {
		t.Fatal(err)
	}

	srcAdminID, srcMemberID := uuid.New(), uuid.New()
	siteID, linkID, segID := uuid.New(), uuid.New(), uuid.New()
	sess1, sess2 := uuid.New(), uuid.New()
	visit1, visit2 := uuid.New(), uuid.New()
	ev1, ev2, ev3 := uuid.New(), uuid.New(), uuid.New()

	pgDump := fmt.Sprintf(`--
-- PostgreSQL database dump
--
SET statement_timeout = 0;

COPY public."user" (user_id, username, display_name, password, role, created_at, updated_at, deleted_at) FROM stdin;
%s	admin	原版管理员	$2b$10$legacyhash	admin	2026-12-10 08:00:00+00	2026-12-10 08:00:00+00	\N
%s	member_sql	SQL导入成员	$2b$10$legacyhash	user	2026-12-10 08:01:00+00	2026-12-10 08:01:00+00	\N
\.

COPY public.website (website_id, name, domain, share_id, reset_at, user_id, team_id, created_at, updated_at, deleted_at) FROM stdin;
%s	PG备份站点	pgdump.example.com	pg-share-1	\N	%s	\N	2026-12-10 08:00:00+00	2026-12-10 08:00:00+00	\N
\.

COPY public.link (link_id, name, url, slug, user_id, created_at, updated_at, deleted_at) FROM stdin;
%s	活动短链	https://pgdump.example.com/go	pg-go-1	%s	2026-12-10 08:02:00+00	2026-12-10 08:02:00+00	\N
\.

COPY public.segment (segment_id, website_id, type, name, parameters, created_at, updated_at) FROM stdin;
%s	%s	segment	浙江访客	{"filters":[{"column":"region","op":"eq","value":"浙江"}]}	2026-12-10 08:02:00+00	2026-12-10 08:02:00+00
\.

COPY public.session (session_id, website_id, browser, os, device, screen, language, country, region, city, created_at) FROM stdin;
%s	%s	Chrome	macOS	desktop	1440x900	zh-CN	CN	浙江	杭州	2026-12-12 09:00:00+00
%s	%s	Safari	iOS	mobile	390x844	zh-CN	CN	广东	深圳	2026-12-12 10:00:00+00
\.

COPY public.event_data (event_data_id, website_id, website_event_id, data_key, string_value, number_value, date_value, data_type, created_at) FROM stdin;
%s	%s	%s	plan	enterprise	\N	\N	1	2026-12-12 09:02:00+00
%s	%s	%s	amount	\N	299	\N	2	2026-12-12 09:02:00+00
\.

COPY public.website_event (event_id, website_id, session_id, visit_id, created_at, url_path, url_query, referrer_path, referrer_query, referrer_domain, page_title, hostname, event_type, event_name, utm_source, utm_medium, utm_campaign) FROM stdin;
%s	%s	%s	%s	2026-12-12 09:00:00+00	/	\N	\N	\N	google.com	首页\t青桔\\N	pgdump.example.com	1	\N	organic	\N	\N
%s	%s	%s	%s	2026-12-12 09:02:00+00	/checkout	\N	\N	\N	google.com	支付页	pgdump.example.com	2	purchase	organic	\N	\N
%s	%s	%s	%s	2026-12-12 10:00:00+00	/docs	\N	\N	\N	github.com	文档中心	pgdump.example.com	1	\N	github	\N	\N
\.
`, srcAdminID, srcMemberID, siteID, srcAdminID, linkID, srcAdminID, segID, siteID,
		sess1, siteID, sess2, siteID,
		uuid.New(), siteID, ev2, uuid.New(), siteID, ev2,
		ev1, siteID, sess1, visit1,
		ev2, siteID, sess1, visit1,
		ev3, siteID, sess2, visit2,
	)

	gzPath := filepath.Join(t.TempDir(), "umami_pg_v3.sql.gz")
	writeGzipFile(t, gzPath, pgDump)
	cpPath := filepath.Join(t.TempDir(), "pg_dump.checkpoint.json")

	src, err := openSQLDumpSourceReader(ctx, gzPath)
	if err != nil {
		t.Fatalf("openSQLDumpSourceReader: %v", err)
	}
	defer src.Close()

	// 即使禁止自动建表，导入也必须在重映射用户或写入断点之前拦截不兼容的目标库。
	if _, err := dstPool.Exec(ctx, "CREATE UNIQUE INDEX incompatible_import_id ON ingest_web_vitals (id)"); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		if _, err := RunWithSource(ctx, src, dstPool, Options{ApplySchema: apply, CheckpointFile: cpPath}, Report{}); err == nil ||
			!strings.Contains(err.Error(), "unique index") {
			t.Fatalf("unsafe import, apply=%v err=%v", apply, err)
		}
	}
	var users int
	if err := dstPool.QueryRow(ctx, "SELECT count(*) FROM iam_users").Scan(&users); err != nil || users != 1 {
		t.Fatalf("users changed before preflight: count=%d err=%v", users, err)
	}
	if _, err := os.Stat(cpPath); !os.IsNotExist(err) {
		t.Fatalf("unexpected checkpoint before preflight: %v", err)
	}
	if _, err := dstPool.Exec(ctx, "DROP INDEX incompatible_import_id"); err != nil {
		t.Fatal(err)
	}
	rep1, err := RunWithSource(ctx, src, dstPool, Options{
		DefaultTimezone: "Asia/Shanghai",
		MergeUsers:      true,
		CheckpointFile:  cpPath,
		BatchSize:       100,
		Verify:          true,
	}, Report{})
	if err != nil {
		t.Fatalf("RunWithSource pg .sql.gz failed: %v", err)
	}
	if rep1.TargetStatus != database.UpgradeDegraded || rep1.SourceSchema.Dialect != DialectSQLDumpPG || rep1.SourceSchema.DetectedVersion != "umami-v3" {
		t.Fatalf("unexpected pg dump schema: %+v", rep1.SourceSchema)
	}
	if rep1.MergedUsers != 1 || rep1.MigratedUsers != 1 || rep1.MigratedWebsites != 1 ||
		rep1.MigratedLinks != 1 || rep1.MigratedSegments != 1 || rep1.MigratedEvents != 3 ||
		rep1.RollupEvents != 3 || !rep1.VerifyPassed {
		t.Fatalf("unexpected pg .sql.gz migration report: %+v", rep1)
	}

	// 校验转义字面量（首页\t青桔\N）与省市、JSONB event_data 正确落库。
	var gotTitle, gotRegion, gotCity string
	if err := dstPool.QueryRow(ctx, `SELECT page_title, region, city FROM ingest_website_events WHERE event_id = $1`, ev1).Scan(&gotTitle, &gotRegion, &gotCity); err != nil {
		t.Fatal(err)
	}
	if gotTitle != "首页\t青桔\\N" || gotRegion != "浙江" || gotCity != "杭州" {
		t.Fatalf("unexpected escaped title or geo: title=%q region=%q city=%q", gotTitle, gotRegion, gotCity)
	}
	var propsRaw []byte
	if err := dstPool.QueryRow(ctx, `SELECT props FROM ingest_website_events WHERE event_id = $1`, ev2).Scan(&propsRaw); err != nil {
		t.Fatal(err)
	}
	var props map[string]any
	if err := json.Unmarshal(propsRaw, &props); err != nil {
		t.Fatal(err)
	}
	if props["plan"] != "enterprise" || props["amount"] != float64(299) {
		t.Fatalf("unexpected folded event_data props from pg dump: %+v", props)
	}

	// 验证基于断点文件（DumpEventOffset=3）重跑时秒级跳过且零重复写入。
	src2, err := openSQLDumpSourceReader(ctx, gzPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src2.Close()
	rep2, err := RunWithSource(ctx, src2, dstPool, Options{
		DefaultTimezone: "Asia/Shanghai",
		MergeUsers:      true,
		CheckpointFile:  cpPath,
		BatchSize:       100,
		Verify:          true,
	}, Report{})
	if err != nil {
		t.Fatalf("resume pg dump run failed: %v", err)
	}
	if !rep2.ResumedFromCheckpoint || rep2.MigratedEvents != 0 || !rep2.VerifyPassed {
		t.Fatalf("expected clean resume with 0 new events, got %+v", rep2)
	}
}

func TestSQLDumpParserMySQLMultiRowInsertPG18(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/postgres?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 sql-dump mysql test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 sql-dump mysql test (postgres unreachable): %v", err)
	}

	dstSchema := fmt.Sprintf("mig_sql_my_%d", (time.Now().UnixNano()+99)%1_000_000)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+dstSchema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+dstSchema+" CASCADE")
	}()
	dstPool := newSchemaPool(t, ctx, dsn, dstSchema)
	defer dstPool.Close()

	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatal(err)
	}

	uID, siteID, sessID := uuid.New(), uuid.New(), uuid.New()
	ev1, ev2 := uuid.New(), uuid.New()

	// 模拟典型 mysqldump 输出：含反引号、/*!40101 ... */、无列清单多元组 INSERT、引号内分号与反斜杠转义。
	mysqlDump := fmt.Sprintf(`-- MySQL dump 10.13  Distrib 8.0.36
/*!40101 SET NAMES utf8mb4 */;

CREATE TABLE `+"`user`"+` (
  `+"`user_id`"+` varchar(36) NOT NULL,
  `+"`username`"+` varchar(255) NOT NULL,
  `+"`password`"+` varchar(60) NOT NULL,
  `+"`role`"+` varchar(50) NOT NULL,
  `+"`created_at`"+` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`+"`user_id`"+`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO `+"`user`"+` VALUES ('%s','mysql_admin','$2b$10$hash','admin','2026-12-10 08:00:00');

CREATE TABLE `+"`website`"+` (
  `+"`website_id`"+` varchar(36) NOT NULL,
  `+"`name`"+` varchar(100) NOT NULL,
  `+"`domain`"+` varchar(500) DEFAULT NULL,
  `+"`share_id`"+` varchar(50) DEFAULT NULL,
  `+"`user_id`"+` varchar(36) DEFAULT NULL,
  `+"`created_at`"+` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`+"`website_id`"+`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO `+"`website`"+` VALUES ('%s','MySQL 历史站点','mysql.example.com','my-share','%s','2026-12-10 08:00:00');

CREATE TABLE `+"`session`"+` (
  `+"`session_id`"+` varchar(36) NOT NULL,
  `+"`website_id`"+` varchar(36) NOT NULL,
  `+"`hostname`"+` varchar(100) DEFAULT NULL,
  `+"`browser`"+` varchar(20) DEFAULT NULL,
  `+"`os`"+` varchar(20) DEFAULT NULL,
  `+"`device`"+` varchar(20) DEFAULT NULL,
  `+"`country`"+` char(2) DEFAULT NULL,
  `+"`subdivision1`"+` varchar(20) DEFAULT NULL,
  `+"`city`"+` varchar(50) DEFAULT NULL,
  `+"`created_at`"+` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`+"`session_id`"+`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO `+"`session`"+` VALUES ('%s','%s','mysql.example.com','Edge','Windows 10','desktop','CN','CN-BJ','北京','2026-12-11 08:00:00');

CREATE TABLE `+"`website_event`"+` (
  `+"`event_id`"+` varchar(36) NOT NULL,
  `+"`website_id`"+` varchar(36) NOT NULL,
  `+"`session_id`"+` varchar(36) NOT NULL,
  `+"`created_at`"+` timestamp NOT NULL,
  `+"`url_path`"+` varchar(500) NOT NULL,
  `+"`page_title`"+` varchar(500) DEFAULT NULL,
  `+"`event_type`"+` int NOT NULL DEFAULT '1',
  `+"`event_name`"+` varchar(50) DEFAULT NULL,
  PRIMARY KEY (`+"`event_id`"+`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO `+"`website_event`"+` VALUES
('%s','%s','%s','2026-12-11 08:00:00','/pricing','O\'Reilly Pricing;
FAQ',1,NULL),
('%s','%s','%s','2026-12-11 08:01:00','/pricing','Checkout',2,'buy_now');

CREATE TABLE `+"`event_data`"+` (
  `+"`event_data_id`"+` varchar(36) NOT NULL,
  `+"`website_id`"+` varchar(36) NOT NULL,
  `+"`website_event_id`"+` varchar(36) NOT NULL,
  `+"`data_key`"+` varchar(500) NOT NULL,
  `+"`string_value`"+` varchar(500) DEFAULT NULL,
  `+"`number_value`"+` decimal(19,4) DEFAULT NULL,
  `+"`data_type`"+` int NOT NULL,
  PRIMARY KEY (`+"`event_data_id`"+`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO `+"`event_data`"+` VALUES ('%s','%s','%s','coupon','SAVE20',NULL,1);
`, uID, siteID, uID, sessID, siteID, ev1, siteID, sessID, ev2, siteID, sessID, uuid.New(), siteID, ev2)

	sqlPath := filepath.Join(t.TempDir(), "umami_mysql_v2.sql")
	if err := os.WriteFile(sqlPath, []byte(mysqlDump), 0o600); err != nil {
		t.Fatal(err)
	}

	src, err := openSQLDumpSourceReader(ctx, sqlPath)
	if err != nil {
		t.Fatalf("openSQLDumpSourceReader mysql: %v", err)
	}
	defer src.Close()

	rep, err := RunWithSource(ctx, src, dstPool, Options{
		DefaultTimezone: "Asia/Shanghai",
		MergeUsers:      true,
		BatchSize:       100,
		Verify:          true,
	}, Report{})
	if err != nil {
		t.Fatalf("RunWithSource mysql .sql failed: %v", err)
	}
	if rep.SourceSchema.Dialect != DialectSQLDumpMySQL || rep.SourceSchema.HasRegionColumn != "session.subdivision1" {
		t.Fatalf("unexpected mysql dump schema: %+v", rep.SourceSchema)
	}
	if rep.MigratedUsers != 1 || rep.MigratedWebsites != 1 || rep.MigratedEvents != 2 || !rep.VerifyPassed {
		t.Fatalf("unexpected mysql dump migration report: %+v", rep)
	}

	var gotTitle, gotRegion, gotCity, gotHost string
	if err := dstPool.QueryRow(ctx, `SELECT page_title, region, city, hostname FROM ingest_website_events WHERE event_id = $1`, ev1).Scan(&gotTitle, &gotRegion, &gotCity, &gotHost); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotTitle, "O'Reilly Pricing;") || !strings.Contains(gotTitle, "FAQ") ||
		gotRegion != "CN-BJ" || gotCity != "北京" || gotHost != "mysql.example.com" {
		t.Fatalf("unexpected mysql migrated ev1: title=%q region=%q city=%q host=%q", gotTitle, gotRegion, gotCity, gotHost)
	}

	var propsRaw []byte
	if err := dstPool.QueryRow(ctx, `SELECT props FROM ingest_website_events WHERE event_id = $1`, ev2).Scan(&propsRaw); err != nil {
		t.Fatal(err)
	}
	var props map[string]any
	if err := json.Unmarshal(propsRaw, &props); err != nil {
		t.Fatal(err)
	}
	if props["coupon"] != "SAVE20" {
		t.Fatalf("unexpected mysql folded event_data props: %+v", props)
	}
}

func TestSQLDumpSourceReader_UmamiV35ShareTableAndTruncatedCopyError(t *testing.T) {
	ctx := context.Background()
	uID, siteID, sessID, evID, shareID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()

	// Umami v3.5+ schema：website 表移除 share_id 列，公开分享改为独立 public.share 表（share_type = 1）。
	dump := fmt.Sprintf(`-- PostgreSQL database dump
COPY public."user" (user_id, username, password, role, created_at) FROM stdin;
%s	owner_v35	$2b$10$hash	admin	2026-12-10 00:00:00+00
\.

COPY public.website (website_id, name, domain, user_id, created_at) FROM stdin;
%s	V35 Site	v35.example.com	%s	2026-12-10 00:00:00+00
\.

COPY public.share (share_id, entity_id, name, share_type, slug, parameters, created_at) FROM stdin;
%s	%s	Public Share	1	share-slug-v35	{}	2026-12-10 00:05:00+00
\.

COPY public.session (session_id, website_id, browser, os, device, country, region, city, created_at) FROM stdin;
%s	%s	Chrome	macOS	desktop	CN	CN-GD	深圳	2026-12-11 08:00:00+00
\.

COPY public.website_event (event_id, website_id, session_id, created_at, url_path, event_type, hostname) FROM stdin;
%s	%s	%s	2026-12-11 08:00:00+00	/	1	v35.example.com
\.
`, uID, siteID, uID, shareID, siteID, sessID, siteID, evID, siteID, sessID)

	sqlPath := filepath.Join(t.TempDir(), "umami_v35.sql")
	if err := os.WriteFile(sqlPath, []byte(dump), 0o600); err != nil {
		t.Fatal(err)
	}

	src, err := openSQLDumpSourceReader(ctx, sqlPath)
	if err != nil {
		t.Fatalf("openSQLDumpSourceReader v3.5: %v", err)
	}
	defer src.Close()

	if feat := src.Schema().Features(); feat.DetectedVersion != "umami-v3" {
		t.Fatalf("expected umami-v3 detected version, got %+v", feat)
	}
	sites, err := src.ListWebsites(ctx, nil)
	if err != nil || len(sites) != 1 || sites[0].ShareID != "share-slug-v35" {
		t.Fatalf("expected share slug from public.share, got sites=%+v err=%v", sites, err)
	}
	counts, err := src.CountAll(ctx, EventFilter{})
	if err != nil || counts.Events != 1 {
		t.Fatalf("expected cached event count 1, got %+v err=%v", counts, err)
	}

	// 校验未以 \. 闭合的截断 COPY 流必须显式报错，禁止静默返回部分成功。
	truncated := strings.TrimSuffix(dump, "\\.\n")
	truncPath := filepath.Join(t.TempDir(), "truncated.sql")
	if err := os.WriteFile(truncPath, []byte(truncated), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openSQLDumpSourceReader(ctx, truncPath); err == nil {
		t.Fatalf("expected error on truncated COPY block, got nil")
	}
}

func TestMigratePGCustomArchivePGDMP_Gzipped(t *testing.T) {
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump not in PATH, skip PGDMP custom archive test")
	}
	if _, err := exec.LookPath("pg_restore"); err != nil {
		t.Skip("pg_restore not in PATH, skip PGDMP custom archive test")
	}

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://localhost:5432/umami_dev?sslmode=disable"
	}
	ctx := context.Background()
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("skip PG18 PGDMP test: %v", err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Skipf("skip PG18 PGDMP test (postgres unreachable): %v", err)
	}

	suffix := (time.Now().UnixNano() + 313) % 1_000_000
	srcSchema := fmt.Sprintf("mig_pgdmp_src_%d", suffix)
	dstSchema := fmt.Sprintf("mig_pgdmp_dst_%d", suffix)
	for _, sc := range []string{srcSchema, dstSchema} {
		if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+sc); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+srcSchema+" CASCADE")
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+dstSchema+" CASCADE")
	}()

	srcPool := newSchemaPool(t, ctx, dsn, srcSchema)
	defer srcPool.Close()
	dstPool := newSchemaPool(t, ctx, dsn, dstSchema)
	defer dstPool.Close()

	if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
		t.Fatal(err)
	}

	uID, siteID, sessID, evID, shareID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := srcPool.Exec(ctx, `
		CREATE TABLE "user" (
			user_id uuid PRIMARY KEY,
			username varchar(255) NOT NULL,
			password varchar(60) NOT NULL,
			role varchar(50) NOT NULL,
			created_at timestamptz DEFAULT now()
		);
		CREATE TABLE website (
			website_id uuid PRIMARY KEY,
			name varchar(100) NOT NULL,
			domain varchar(500),
			user_id uuid,
			created_at timestamptz DEFAULT now()
		);
		CREATE TABLE share (
			share_id uuid PRIMARY KEY,
			entity_id uuid NOT NULL,
			name varchar(200) NOT NULL,
			share_type integer NOT NULL,
			slug varchar(100) NOT NULL,
			parameters jsonb NOT NULL DEFAULT '{}'::jsonb,
			created_at timestamptz DEFAULT now()
		);
		CREATE TABLE session (
			session_id uuid PRIMARY KEY,
			website_id uuid NOT NULL,
			browser varchar(20),
			os varchar(20),
			device varchar(20),
			country char(2),
			region varchar(20),
			city varchar(50),
			created_at timestamptz DEFAULT now()
		);
		CREATE TABLE website_event (
			event_id uuid PRIMARY KEY,
			website_id uuid NOT NULL,
			session_id uuid NOT NULL,
			created_at timestamptz NOT NULL,
			url_path varchar(500) NOT NULL,
			event_type integer NOT NULL DEFAULT 1,
			hostname varchar(100)
		);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO "user" (user_id, username, password, role) VALUES ($1,'pgdmp_owner','$2b$10$hash','admin')`, uID); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO website (website_id, name, domain, user_id) VALUES ($1,'PGDMP 站点','pgdmp.example.com',$2)`, siteID, uID); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO share (share_id, entity_id, name, share_type, slug) VALUES ($1,$2,'公开页',1,'pgdmp-share-01')`, shareID, siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO session (session_id, website_id, browser, os, device, country, region, city) VALUES ($1,$2,'Chrome','macOS','desktop','CN','CN-SH','上海')`, sessID, siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := srcPool.Exec(ctx, `INSERT INTO website_event (event_id, website_id, session_id, created_at, url_path, event_type, hostname) VALUES ($1,$2,$3,'2026-12-12 10:00:00+00','/home',1,'pgdmp.example.com')`, evID, siteID, sessID); err != nil {
		t.Fatal(err)
	}

	// 使用真实 pg_dump -Fc 导出 PGDMP 自定义二进制归档，再外层包裹 gzip 模拟面板 .sql.gz 备份。
	pgDumpOut, err := exec.CommandContext(ctx, "pg_dump", "-Fc", "-n", srcSchema, dsn).Output()
	if err != nil {
		t.Fatalf("pg_dump -Fc failed: %v", err)
	}
	gzPath := filepath.Join(t.TempDir(), "panel_backup.sql.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	if _, err := gw.Write(pgDumpOut); err != nil {
		_ = gw.Close()
		_ = f.Close()
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	src, err := openSQLDumpSourceReader(ctx, gzPath)
	if err != nil {
		t.Fatalf("openSQLDumpSourceReader PGDMP .sql.gz failed: %v", err)
	}
	defer src.Close()

	rep, err := RunWithSource(ctx, src, dstPool, Options{
		DefaultTimezone: "Asia/Shanghai",
		MergeUsers:      true,
		BatchSize:       100,
		Verify:          true,
	}, Report{})
	if err != nil {
		t.Fatalf("RunWithSource PGDMP .sql.gz failed: %v", err)
	}
	if rep.SourceSchema.Dialect != DialectSQLDumpPGCustom {
		t.Fatalf("expected dialect %q, got %q", DialectSQLDumpPGCustom, rep.SourceSchema.Dialect)
	}
	if rep.MigratedUsers != 1 || rep.MigratedWebsites != 1 || rep.MigratedEvents != 1 || !rep.VerifyPassed {
		t.Fatalf("unexpected PGDMP migration report: %+v", rep)
	}
	var gotShare string
	if err := dstPool.QueryRow(ctx, `SELECT share_id FROM workspace_websites WHERE id = $1`, siteID).Scan(&gotShare); err != nil {
		t.Fatal(err)
	}
	if gotShare != "pgdmp-share-01" {
		t.Fatalf("expected share_id pgdmp-share-01 from public.share, got %q", gotShare)
	}

	// 验证损坏的 PGDMP .sql.gz 必须在读取阶段显式报错，严禁静默落盘部分数据。
	rawBytes, err := os.ReadFile(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(t.TempDir(), "corrupt_pgdmp.sql.gz")
	if err := os.WriteFile(corruptPath, rawBytes[:len(rawBytes)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openSQLDumpSourceReader(ctx, corruptPath); err == nil {
		t.Fatalf("expected error on corrupted/truncated PGDMP .sql.gz, got nil")
	}
}
