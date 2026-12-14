package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

// Options 定义原版 Umami v2/v3 PostgreSQL 至 Umami Go 离线迁移的运行参数。
type Options struct {
	SourceDSN       string
	TargetDSN       string
	DefaultTimezone string
	TempPassword    string
	BatchSize       int
	ApplySchema     bool
	DryRun          bool
	SkipRollup      bool
}

// Report 汇总单次离线迁移的源库扫描量、目标库写入量与汇总推进结果。
type Report struct {
	DryRun                bool      `json:"dry_run"`
	DefaultTimezone       string    `json:"default_timezone"`
	SourceUsers           int64     `json:"source_users"`
	SourceTeams           int64     `json:"source_teams"`
	SourceTeamMembers     int64     `json:"source_team_members"`
	SourceWebsites        int64     `json:"source_websites"`
	SourceEvents          int64     `json:"source_events"`
	MigratedUsers         int64     `json:"migrated_users"`
	MigratedTeams         int64     `json:"migrated_teams"`
	MigratedTeamMembers   int64     `json:"migrated_team_members"`
	MigratedWebsites      int64     `json:"migrated_websites"`
	MigratedEvents        int64     `json:"migrated_events"`
	SkippedExistingEvents int64     `json:"skipped_existing_events"`
	RollupBatches         int       `json:"rollup_batches"`
	RollupEvents          int       `json:"rollup_events"`
	StartedAt             time.Time `json:"started_at"`
	FinishedAt            time.Time `json:"finished_at"`
}

// Run 按外键依赖顺序（用户 → 团队 → 团队成员 → 站点 → 核心事件与属性 → Rollup 精确位图）
// 执行幂等、可续传的离线迁移。
func Run(ctx context.Context, opts Options) (Report, error) {
	if strings.TrimSpace(opts.SourceDSN) == "" {
		return Report{}, errors.New("source-dsn is required")
	}
	if !opts.DryRun && strings.TrimSpace(opts.TargetDSN) == "" {
		return Report{}, errors.New("target-dsn is required unless --dry-run is set")
	}
	tz := strings.TrimSpace(opts.DefaultTimezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return Report{}, fmt.Errorf("invalid default-tz %q: %w", tz, err)
	}
	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 2000
	}
	if batchSize < 100 || batchSize > 20000 {
		return Report{}, fmt.Errorf("batch-size must be within [100, 20000], got %d", batchSize)
	}

	report := Report{
		DryRun:          opts.DryRun,
		DefaultTimezone: tz,
		StartedAt:       time.Now().UTC(),
	}

	srcPool, err := pgxpool.New(ctx, opts.SourceDSN)
	if err != nil {
		return Report{}, fmt.Errorf("connect source database: %w", err)
	}
	defer srcPool.Close()
	if err := srcPool.Ping(ctx); err != nil {
		return Report{}, fmt.Errorf("ping source database: %w", err)
	}

	if err := countSourceTables(ctx, srcPool, &report); err != nil {
		return Report{}, err
	}
	if opts.DryRun {
		report.FinishedAt = time.Now().UTC()
		return report, nil
	}

	dstPool, err := pgxpool.New(ctx, opts.TargetDSN)
	if err != nil {
		return Report{}, fmt.Errorf("connect target database: %w", err)
	}
	defer dstPool.Close()
	if err := dstPool.Ping(ctx); err != nil {
		return Report{}, fmt.Errorf("ping target database: %w", err)
	}

	if opts.ApplySchema {
		if _, err := database.RunEmbeddedMigrations(ctx, dstPool, fxapp.OrderedSeatMigrations()); err != nil {
			return Report{}, fmt.Errorf("apply target embedded migrations: %w", err)
		}
	}

	return RunWithPools(ctx, srcPool, dstPool, opts, report)
}

// RunWithPools 在已建好的源/目标连接池上执行迁移，便于 CLI 主入口与隔离 Schema 实库测试复用。
func RunWithPools(
	ctx context.Context,
	srcPool, dstPool *pgxpool.Pool,
	opts Options,
	report Report,
) (Report, error) {
	tz := strings.TrimSpace(opts.DefaultTimezone)
	if tz == "" {
		tz = "UTC"
	}
	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 2000
	}

	// 为原版 bcrypt 账号准备 Argon2id 占位/临时散列（若源库已含 $argon2id$ 则直接保留）。
	tempPass := opts.TempPassword
	if tempPass == "" {
		var rnd [24]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return Report{}, err
		}
		tempPass = "UmamiMig!" + hex.EncodeToString(rnd[:])
	}
	fallbackArgon2Hash, err := authncrypto.NewArgon2idHasher().Hash(tempPass)
	if err != nil {
		return Report{}, fmt.Errorf("hash fallback argon2id password: %w", err)
	}

	txMgr := database.NewPoolManager(dstPool, dstPool)

	fallbackOwnerID, migratedUsers, err := migrateUsers(ctx, srcPool, txMgr, fallbackArgon2Hash)
	if err != nil {
		return Report{}, err
	}
	report.MigratedUsers = migratedUsers

	migratedTeams, err := migrateTeams(ctx, srcPool, txMgr)
	if err != nil {
		return Report{}, err
	}
	report.MigratedTeams = migratedTeams

	migratedMembers, err := migrateTeamMembers(ctx, srcPool, txMgr)
	if err != nil {
		return Report{}, err
	}
	report.MigratedTeamMembers = migratedMembers

	migratedWebsites, err := migrateWebsites(ctx, srcPool, txMgr, tz, fallbackOwnerID)
	if err != nil {
		return Report{}, err
	}
	report.MigratedWebsites = migratedWebsites

	flusher := eventcmd.NewFlushEvents(txMgr, eventrepo.NewEventRepo())
	migratedEvents, skippedEvents, err := migrateEvents(ctx, srcPool, dstPool, flusher, batchSize)
	if err != nil {
		return Report{}, err
	}
	report.MigratedEvents = migratedEvents
	report.SkippedExistingEvents = skippedEvents

	if !opts.SkipRollup && migratedEvents > 0 {
		evRepo := eventrepo.NewEventRepo()
		wRepo := websiterepo.NewWebsiteRepo()
		rRepo := rolluprepo.NewRollupRepo()
		rollupUC := rollupcmd.NewAdvanceWatermarks(
			txMgr,
			fxapp.NewIngestBatchSourceAdapter(evRepo),
			fxapp.NewWebsiteTimezoneAdapter(wRepo),
			rRepo,
		)
		for {
			adv, advErr := rollupUC.Handle(ctx, 50)
			if advErr != nil {
				return Report{}, fmt.Errorf("advance rollup watermarks: %w", advErr)
			}
			report.RollupBatches += adv.BatchesProcessed
			report.RollupEvents += adv.EventsAggregated
			if adv.BatchesProcessed == 0 {
				break
			}
		}
	}

	report.FinishedAt = time.Now().UTC()
	return report, nil
}

func countSourceTables(ctx context.Context, src *pgxpool.Pool, report *Report) error {
	if err := src.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM "user"`).Scan(&report.SourceUsers); err != nil {
		return fmt.Errorf("count source users: %w", err)
	}
	if tableExists(ctx, src, "team") {
		if err := src.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM team`).Scan(&report.SourceTeams); err != nil {
			return fmt.Errorf("count source teams: %w", err)
		}
	}
	if tableExists(ctx, src, "team_user") {
		if err := src.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM team_user`).Scan(&report.SourceTeamMembers); err != nil {
			return fmt.Errorf("count source team_user: %w", err)
		}
	}
	if err := src.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM website`).Scan(&report.SourceWebsites); err != nil {
		return fmt.Errorf("count source websites: %w", err)
	}
	if err := src.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM website_event`).Scan(&report.SourceEvents); err != nil {
		return fmt.Errorf("count source website_event: %w", err)
	}
	return nil
}

func tableExists(ctx context.Context, pool *pgxpool.Pool, name string) bool {
	var reg pgtype.Text
	err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, name).Scan(&reg)
	return err == nil && reg.Valid && reg.String != ""
}

func migrateUsers(
	ctx context.Context,
	src *pgxpool.Pool,
	txMgr database.TransactionManager,
	fallbackArgon2Hash string,
) (uuid.UUID, int64, error) {
	rows, err := src.Query(ctx, `
		SELECT user_id, username, password, role, created_at, updated_at, deleted_at
		FROM "user"
		ORDER BY created_at ASC, user_id ASC
	`)
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("read source users: %w", err)
	}
	defer rows.Close()

	type srcUser struct {
		id        uuid.UUID
		username  string
		hash      string
		role      string
		disabled  bool
		createdAt time.Time
		updatedAt time.Time
	}

	var list []srcUser
	var fallbackOwner uuid.UUID
	for rows.Next() {
		var u srcUser
		var createdAt, updatedAt, deletedAt pgtype.Timestamptz
		var rawRole, rawPass pgtype.Text
		if err := rows.Scan(&u.id, &u.username, &rawPass, &rawRole, &createdAt, &updatedAt, &deletedAt); err != nil {
			return uuid.Nil, 0, fmt.Errorf("scan source user: %w", err)
		}
		u.role = mapUserRole(rawRole.String)
		u.disabled = deletedAt.Valid
		if strings.HasPrefix(rawPass.String, "$argon2id$") {
			u.hash = rawPass.String
		} else {
			u.hash = fallbackArgon2Hash
		}
		u.createdAt = nonZeroTime(createdAt, time.Now().UTC())
		u.updatedAt = nonZeroTime(updatedAt, u.createdAt)
		if fallbackOwner == uuid.Nil || (u.role == "admin" && !u.disabled) {
			fallbackOwner = u.id
		}
		list = append(list, u)
	}
	if err := rows.Err(); err != nil {
		return uuid.Nil, 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, u := range list {
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_users (id, username, password_hash, role, disabled, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
				ON CONFLICT (id) DO NOTHING
			`, u.id, u.username, u.hash, u.role, u.disabled, u.createdAt, u.updatedAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_users %s: %w", u.username, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return uuid.Nil, 0, err
	}
	return fallbackOwner, inserted, nil
}

func migrateTeams(ctx context.Context, src *pgxpool.Pool, txMgr database.TransactionManager) (int64, error) {
	if !tableExists(ctx, src, "team") {
		return 0, nil
	}
	rows, err := src.Query(ctx, `
		SELECT team_id, name, access_code, created_at, updated_at
		FROM team
		WHERE deleted_at IS NULL
		ORDER BY created_at ASC, team_id ASC
	`)
	if err != nil {
		return 0, fmt.Errorf("read source teams: %w", err)
	}
	defer rows.Close()

	type srcTeam struct {
		id         uuid.UUID
		name       string
		accessCode pgtype.Text
		createdAt  time.Time
		updatedAt  time.Time
	}
	var list []srcTeam
	for rows.Next() {
		var t srcTeam
		var createdAt, updatedAt pgtype.Timestamptz
		if err := rows.Scan(&t.id, &t.name, &t.accessCode, &createdAt, &updatedAt); err != nil {
			return 0, fmt.Errorf("scan source team: %w", err)
		}
		t.createdAt = nonZeroTime(createdAt, time.Now().UTC())
		t.updatedAt = nonZeroTime(updatedAt, t.createdAt)
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, t := range list {
			var code any
			if t.accessCode.Valid && strings.TrimSpace(t.accessCode.String) != "" {
				code = strings.TrimSpace(t.accessCode.String)
			}
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_teams (id, name, access_code, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (id) DO NOTHING
			`, t.id, t.name, code, t.createdAt, t.updatedAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_teams %s: %w", t.id, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

func migrateTeamMembers(ctx context.Context, src *pgxpool.Pool, txMgr database.TransactionManager) (int64, error) {
	if !tableExists(ctx, src, "team_user") {
		return 0, nil
	}
	rows, err := src.Query(ctx, `
		SELECT id, team_id, user_id, role, created_at
		FROM team_user
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return 0, fmt.Errorf("read source team_user: %w", err)
	}
	defer rows.Close()

	type srcMember struct {
		id        uuid.UUID
		teamID    uuid.UUID
		userID    uuid.UUID
		role      string
		createdAt time.Time
	}
	var list []srcMember
	for rows.Next() {
		var m srcMember
		var rawRole pgtype.Text
		var createdAt pgtype.Timestamptz
		if err := rows.Scan(&m.id, &m.teamID, &m.userID, &rawRole, &createdAt); err != nil {
			return 0, fmt.Errorf("scan source team_user: %w", err)
		}
		m.role = mapTeamRole(rawRole.String)
		m.createdAt = nonZeroTime(createdAt, time.Now().UTC())
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, m := range list {
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_team_members (id, team_id, user_id, role, created_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (team_id, user_id) DO NOTHING
			`, m.id, m.teamID, m.userID, m.role, m.createdAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_team_members %s: %w", m.id, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

func migrateWebsites(
	ctx context.Context,
	src *pgxpool.Pool,
	txMgr database.TransactionManager,
	defaultTZ string,
	fallbackOwnerID uuid.UUID,
) (int64, error) {
	rows, err := src.Query(ctx, `
		SELECT website_id, name, domain, share_id, reset_at, user_id, team_id, created_at, updated_at, deleted_at
		FROM website
		ORDER BY created_at ASC, website_id ASC
	`)
	if err != nil {
		return 0, fmt.Errorf("read source websites: %w", err)
	}
	defer rows.Close()

	type srcSite struct {
		id        uuid.UUID
		userID    uuid.UUID
		teamID    *uuid.UUID
		name      string
		domain    string
		shareID   *string
		resetAt   *time.Time
		createdAt time.Time
		updatedAt time.Time
		deletedAt *time.Time
	}
	var list []srcSite
	for rows.Next() {
		var s srcSite
		var rawDomain, rawShare pgtype.Text
		var rawUserID, rawTeamID pgtype.UUID
		var resetAt, createdAt, updatedAt, deletedAt pgtype.Timestamptz
		if err := rows.Scan(
			&s.id, &s.name, &rawDomain, &rawShare, &resetAt,
			&rawUserID, &rawTeamID, &createdAt, &updatedAt, &deletedAt,
		); err != nil {
			return 0, fmt.Errorf("scan source website: %w", err)
		}
		if rawUserID.Valid {
			s.userID = uuid.UUID(rawUserID.Bytes)
		} else {
			s.userID = fallbackOwnerID
		}
		if s.userID == uuid.Nil {
			return 0, fmt.Errorf("website %s has no owner user_id and no fallback user", s.id)
		}
		if rawTeamID.Valid {
			tid := uuid.UUID(rawTeamID.Bytes)
			s.teamID = &tid
		}
		s.domain = strings.TrimSpace(rawDomain.String)
		if s.domain == "" {
			s.domain = "migrated.local"
		}
		if rawShare.Valid && strings.TrimSpace(rawShare.String) != "" {
			sh := strings.TrimSpace(rawShare.String)
			s.shareID = &sh
		}
		if resetAt.Valid {
			t := resetAt.Time.UTC()
			s.resetAt = &t
		}
		if deletedAt.Valid {
			t := deletedAt.Time.UTC()
			s.deletedAt = &t
		}
		s.createdAt = nonZeroTime(createdAt, time.Now().UTC())
		s.updatedAt = nonZeroTime(updatedAt, s.createdAt)
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, s := range list {
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO workspace_websites (
					id, user_id, team_id, name, domain, share_id, report_timezone,
					reset_at, created_at, updated_at, deleted_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (id) DO NOTHING
			`, s.id, s.userID, s.teamID, s.name, s.domain, s.shareID, defaultTZ, s.resetAt, s.createdAt, s.updatedAt, s.deletedAt)
			if execErr != nil {
				return fmt.Errorf("insert workspace_websites %s: %w", s.id, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

func migrateEvents(
	ctx context.Context,
	src, dst *pgxpool.Pool,
	flusher *eventcmd.FlushEvents,
	batchSize int,
) (int64, int64, error) {
	hasEventData := tableExists(ctx, src, "event_data")

	var (
		cursorTime = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		cursorID   = uuid.Nil
		migrated   int64
		skipped    int64
	)

	for {
		rows, err := src.Query(ctx, `
			SELECT
				e.event_id,
				e.website_id,
				e.session_id,
				e.visit_id,
				e.created_at,
				COALESCE(e.url_path, '/'),
				COALESCE(e.url_query, ''),
				COALESCE(e.referrer_path, ''),
				COALESCE(e.referrer_query, ''),
				COALESCE(e.referrer_domain, ''),
				COALESCE(e.page_title, ''),
				COALESCE(e.event_type, 1),
				COALESCE(e.event_name, ''),
				COALESCE(e.utm_source, ''),
				COALESCE(e.utm_medium, ''),
				COALESCE(e.utm_campaign, ''),
				COALESCE(s.hostname, ''),
				COALESCE(s.browser, ''),
				COALESCE(s.os, ''),
				COALESCE(s.device, ''),
				COALESCE(s.screen, ''),
				COALESCE(s.language, ''),
				COALESCE(s.country, '')
			FROM website_event e
			LEFT JOIN session s ON s.session_id = e.session_id
			WHERE (e.created_at, e.event_id) > ($1, $2)
			ORDER BY e.created_at ASC, e.event_id ASC
			LIMIT $3
		`, cursorTime, cursorID, batchSize)
		if err != nil {
			return migrated, skipped, fmt.Errorf("read source website_event batch: %w", err)
		}

		batch := make([]eventdomain.NormalizedEvent, 0, batchSize)
		batchIDs := make([]uuid.UUID, 0, batchSize)
		for rows.Next() {
			var (
				evID, siteID, sessID uuid.UUID
				rawVisitID           pgtype.UUID
				createdAt            time.Time
				urlPath, urlQuery    string
				refPath, refQuery    string
				refDomain, pageTitle string
				eventType            int16
				eventName            string
				utmSrc, utmMed       string
				utmCamp              string
				hostname, browser    string
				osName, device       string
				screen, lang         string
				country              string
			)
			if err := rows.Scan(
				&evID, &siteID, &sessID, &rawVisitID, &createdAt,
				&urlPath, &urlQuery, &refPath, &refQuery, &refDomain,
				&pageTitle, &eventType, &eventName, &utmSrc, &utmMed, &utmCamp,
				&hostname, &browser, &osName, &device, &screen, &lang, &country,
			); err != nil {
				rows.Close()
				return migrated, skipped, fmt.Errorf("scan source website_event: %w", err)
			}

			createdUTC := createdAt.UTC()
			var visitID uuid.UUID
			if rawVisitID.Valid {
				visitID = uuid.UUID(rawVisitID.Bytes)
			} else {
				visitID = eventdomain.DeriveVisitID(sessID, createdUTC)
			}
			if eventType != eventdomain.EventTypeCustom {
				eventType = eventdomain.EventTypePageview
			}

			ev := eventdomain.NormalizedEvent{
				EventID:        evID,
				WebsiteID:      siteID,
				SaltPeriod:     eventdomain.MonthSaltPeriod(createdUTC),
				SessionID:      sessID,
				VisitID:        visitID,
				EventType:      eventType,
				URLPath:        clampStr(urlPath, 500),
				URLQuery:       clampStr(urlQuery, 500),
				ReferrerPath:   clampStr(refPath, 500),
				ReferrerQuery:  clampStr(refQuery, 500),
				ReferrerDomain: clampStr(refDomain, 500),
				PageTitle:      clampStr(pageTitle, 500),
				Hostname:       clampStr(hostname, 100),
				Browser:        clampStr(browser, 40),
				OS:             clampStr(osName, 40),
				Device:         clampStr(device, 20),
				Screen:         clampStr(screen, 20),
				Language:       clampStr(lang, 35),
				Country:        clampCountry(country),
				UTMSource:      clampStr(utmSrc, 255),
				UTMMedium:      clampStr(utmMed, 255),
				UTMCampaign:    clampStr(utmCamp, 255),
				EventName:      clampStr(eventName, 50),
				CreatedAt:      createdUTC,
			}
			batch = append(batch, ev)
			batchIDs = append(batchIDs, evID)
			cursorTime = createdUTC
			cursorID = evID
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return migrated, skipped, rowsErr
		}
		if len(batch) == 0 {
			break
		}

		// 若源库存在 event_data 属性表，则按批次聚合折叠为 JSONB props。
		if hasEventData {
			propsMap, err := loadBatchEventProps(ctx, src, batchIDs)
			if err != nil {
				return migrated, skipped, err
			}
			for i := range batch {
				if rawProps, ok := propsMap[batch[i].EventID]; ok {
					batch[i].Props = rawProps
				}
			}
		}

		// 幂等去重：过滤目标库已落库的 event_id，确保重复执行不产生主键冲突或重复汇总计数。
		existing, err := findExistingEventIDs(ctx, dst, batch)
		if err != nil {
			return migrated, skipped, err
		}
		toWrite := make([]eventdomain.NormalizedEvent, 0, len(batch))
		for _, ev := range batch {
			if existing[ev.EventID] {
				skipped++
				continue
			}
			toWrite = append(toWrite, ev)
		}

		if len(toWrite) > 0 {
			n, err := flusher.Handle(ctx, toWrite)
			if err != nil {
				return migrated, skipped, fmt.Errorf("flush migrated events batch: %w", err)
			}
			migrated += n
		}
		if len(batch) < batchSize {
			break
		}
	}

	return migrated, skipped, nil
}

func loadBatchEventProps(ctx context.Context, src *pgxpool.Pool, eventIDs []uuid.UUID) (map[uuid.UUID]json.RawMessage, error) {
	rows, err := src.Query(ctx, `
		SELECT website_event_id, data_key, string_value, number_value, date_value, data_type
		FROM event_data
		WHERE website_event_id = ANY($1::uuid[])
	`, eventIDs)
	if err != nil {
		return nil, fmt.Errorf("read source event_data: %w", err)
	}
	defer rows.Close()

	grouped := make(map[uuid.UUID]map[string]any)
	for rows.Next() {
		var (
			evID      uuid.UUID
			key       string
			strVal    pgtype.Text
			numVal    pgtype.Float8
			dateVal   pgtype.Timestamptz
			dataType  int32
		)
		if err := rows.Scan(&evID, &key, &strVal, &numVal, &dateVal, &dataType); err != nil {
			return nil, fmt.Errorf("scan event_data: %w", err)
		}
		m, ok := grouped[evID]
		if !ok {
			m = make(map[string]any)
			grouped[evID] = m
		}
		switch {
		case dataType == 2 && numVal.Valid:
			m[key] = numVal.Float64
		case dataType == 4 && dateVal.Valid:
			m[key] = dateVal.Time.UTC().Format(time.RFC3339)
		case strVal.Valid:
			m[key] = strVal.String
		case numVal.Valid:
			m[key] = numVal.Float64
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make(map[uuid.UUID]json.RawMessage, len(grouped))
	for evID, kv := range grouped {
		raw, err := json.Marshal(kv)
		if err == nil && len(raw) <= 8192 {
			out[evID] = json.RawMessage(raw)
		}
	}
	return out, nil
}

func findExistingEventIDs(ctx context.Context, dst *pgxpool.Pool, batch []eventdomain.NormalizedEvent) (map[uuid.UUID]bool, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	minAt := batch[0].CreatedAt
	maxAt := batch[0].CreatedAt
	ids := make([]uuid.UUID, 0, len(batch))
	siteSet := make(map[uuid.UUID]bool)
	sites := make([]uuid.UUID, 0, 4)
	for _, ev := range batch {
		ids = append(ids, ev.EventID)
		if ev.CreatedAt.Before(minAt) {
			minAt = ev.CreatedAt
		}
		if ev.CreatedAt.After(maxAt) {
			maxAt = ev.CreatedAt
		}
		if !siteSet[ev.WebsiteID] {
			siteSet[ev.WebsiteID] = true
			sites = append(sites, ev.WebsiteID)
		}
	}

	rows, err := dst.Query(ctx, `
		SELECT event_id
		FROM ingest_website_events
		WHERE website_id = ANY($1::uuid[])
		  AND created_at >= $2
		  AND created_at <= $3
		  AND event_id = ANY($4::uuid[])
	`, sites, minAt, maxAt, ids)
	if err != nil {
		return nil, fmt.Errorf("check existing migrated events: %w", err)
	}
	defer rows.Close()

	found := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[id] = true
	}
	return found, rows.Err()
}

func mapUserRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "admin":
		return "admin"
	case "view-only":
		return "view-only"
	default:
		return "user"
	}
}

func mapTeamRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "team-owner", "owner":
		return "team-owner"
	case "team-manager", "manager":
		return "team-manager"
	case "team-view-only", "view-only":
		return "team-view-only"
	default:
		return "team-member"
	}
}

func nonZeroTime(ts pgtype.Timestamptz, fallback time.Time) time.Time {
	if ts.Valid {
		return ts.Time.UTC()
	}
	return fallback.UTC()
}

func clampStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func clampCountry(raw string) string {
	c := strings.ToUpper(strings.TrimSpace(raw))
	if len(c) != 2 {
		return ""
	}
	return c
}
