package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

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

// Options 定义原版 Umami v2/v3（PostgreSQL / MySQL 在线库或 .sql/.sql.gz 备份）至 Umami Go 离线迁移的运行参数。
type Options struct {
	SourceDSN       string
	SourceSQL       string
	SourceType      string // "auto" | "postgres" | "mysql"
	TargetDSN       string
	DefaultTimezone string
	TempPassword    string
	MergeUsers      bool
	OwnerUsername   string
	WebsiteIDs      []uuid.UUID
	Since           *time.Time
	Until           *time.Time
	CheckpointFile  string
	BatchSize       int
	ApplySchema     bool
	DryRun          bool
	SkipRollup      bool
	Verify          bool
}

// Report 汇总单次离线迁移的源库探测能力、扫描量、写入/合并量、汇总推进与源/目标对账结果。
type Report struct {
	TargetStatus          string               `json:"target_status,omitempty"`
	DryRun                bool                 `json:"dry_run"`
	DefaultTimezone       string               `json:"default_timezone"`
	SourceSchema          SchemaFeatures       `json:"source_schema"`
	ResumedFromCheckpoint bool                 `json:"resumed_from_checkpoint"`
	SourceUsers           int64                `json:"source_users"`
	SourceTeams           int64                `json:"source_teams"`
	SourceTeamMembers     int64                `json:"source_team_members"`
	SourceWebsites        int64                `json:"source_websites"`
	SourceLinks           int64                `json:"source_links"`
	SourcePixels          int64                `json:"source_pixels"`
	SourceSegments        int64                `json:"source_segments"`
	SourceBoards          int64                `json:"source_boards"`
	SourceEvents          int64                `json:"source_events"`
	MigratedUsers         int64                `json:"migrated_users"`
	MergedUsers           int64                `json:"merged_users"`
	MigratedTeams         int64                `json:"migrated_teams"`
	MigratedTeamMembers   int64                `json:"migrated_team_members"`
	MigratedWebsites      int64                `json:"migrated_websites"`
	MigratedLinks         int64                `json:"migrated_links"`
	MigratedPixels        int64                `json:"migrated_pixels"`
	MigratedSegments      int64                `json:"migrated_segments"`
	MigratedBoards        int64                `json:"migrated_boards"`
	MigratedEvents        int64                `json:"migrated_events"`
	SkippedExistingEvents int64                `json:"skipped_existing_events"`
	SkippedOrphanEvents   int64                `json:"skipped_orphan_events"`
	RollupBatches         int                  `json:"rollup_batches"`
	RollupEvents          int                  `json:"rollup_events"`
	VerifyExecuted        bool                 `json:"verify_executed"`
	VerifyPassed          bool                 `json:"verify_passed"`
	Verification          []WebsiteVerifyStats `json:"verification,omitempty"`
	StartedAt             time.Time            `json:"started_at"`
	FinishedAt            time.Time            `json:"finished_at"`
}

// Run 按外键拓扑顺序（用户合并重映射 → 团队 → 成员 → 站点 → 短链/像素/分段/看板 → 核心事件与属性 → Rollup → 核对）
// 执行幂等、支持断点续传的离线迁移。
func Run(ctx context.Context, opts Options) (Report, error) {
	hasDSN := strings.TrimSpace(opts.SourceDSN) != ""
	hasSQL := strings.TrimSpace(opts.SourceSQL) != ""
	if !hasDSN && !hasSQL {
		return Report{}, errors.New("either --source-dsn or --source-sql is required")
	}
	if hasDSN && hasSQL {
		return Report{}, errors.New("--source-dsn and --source-sql are mutually exclusive")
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
	if opts.Since != nil && opts.Until != nil && opts.Since.After(*opts.Until) {
		return Report{}, errors.New("since must not be after until")
	}

	var (
		src SourceReader
		err error
	)
	if hasSQL {
		src, err = openSQLDumpSourceReader(ctx, opts.SourceSQL)
	} else {
		src, err = openSourceReader(ctx, opts.SourceType, opts.SourceDSN)
	}
	if err != nil {
		return Report{}, err
	}
	defer src.Close()

	filter := EventFilter{
		WebsiteIDs: opts.WebsiteIDs,
		Since:      opts.Since,
		Until:      opts.Until,
	}

	startedAt := time.Now().UTC()
	counts, err := src.CountAll(ctx, filter)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		DryRun:            opts.DryRun,
		DefaultTimezone:   tz,
		SourceSchema:      src.Schema().Features(),
		SourceUsers:       counts.Users,
		SourceTeams:       counts.Teams,
		SourceTeamMembers: counts.TeamMembers,
		SourceWebsites:    counts.Websites,
		SourceLinks:       counts.Links,
		SourcePixels:      counts.Pixels,
		SourceSegments:    counts.Segments,
		SourceBoards:      counts.Boards,
		SourceEvents:      counts.Events,
		StartedAt:         startedAt,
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

	return RunWithSource(ctx, src, dstPool, opts, report)
}

// RunWithPools 在已建好的 PostgreSQL 源/目标连接池上执行迁移，保持对既有测试与嵌入式调用的兼容。
func RunWithPools(
	ctx context.Context,
	srcPool, dstPool *pgxpool.Pool,
	opts Options,
	report Report,
) (Report, error) {
	src, err := newPGSourceReaderFromPool(ctx, srcPool, false)
	if err != nil {
		return Report{}, err
	}
	if report.StartedAt.IsZero() {
		report.StartedAt = time.Now().UTC()
	}
	report.SourceSchema = src.Schema().Features()
	if report.SourceUsers == 0 && report.SourceWebsites == 0 && report.SourceEvents == 0 {
		counts, cErr := src.CountAll(ctx, EventFilter{
			WebsiteIDs: opts.WebsiteIDs,
			Since:      opts.Since,
			Until:      opts.Until,
		})
		if cErr != nil {
			return Report{}, cErr
		}
		report.SourceUsers = counts.Users
		report.SourceTeams = counts.Teams
		report.SourceTeamMembers = counts.TeamMembers
		report.SourceWebsites = counts.Websites
		report.SourceLinks = counts.Links
		report.SourcePixels = counts.Pixels
		report.SourceSegments = counts.Segments
		report.SourceBoards = counts.Boards
		report.SourceEvents = counts.Events
	}
	return RunWithSource(ctx, src, dstPool, opts, report)
}

// RunWithSource 基于抽象 SourceReader（PG 或 MySQL）与目标 PG18 连接池执行完整迁移流程。
func RunWithSource(
	ctx context.Context,
	src SourceReader,
	dstPool *pgxpool.Pool,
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
	if report.StartedAt.IsZero() {
		report.StartedAt = time.Now().UTC()
	}
	report.DefaultTimezone = tz
	report.SourceSchema = src.Schema().Features()
	if opts.DryRun {
		report.DryRun = true
		report.FinishedAt = time.Now().UTC()
		return report, nil
	}

	// CLI、连接池及离线文件共用此入口。关闭自动迁移只跳过 DDL，不能跳过安全检查。
	target, _, err := database.PrepareDatabase(ctx, dstPool, fxapp.OrderedSeatMigrations(), opts.ApplySchema)
	if err != nil {
		return Report{}, fmt.Errorf("target database preflight: %w", err)
	}
	report.TargetStatus = target.Status
	if warning := target.Warning(); warning != "" {
		slog.Warn(warning, "status", target.Status)
	}

	// 为原版 bcrypt 账号准备 Argon2id 占位或临时散列（源库已为 $argon2id$ 时直接保留）。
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

	// 1. 迁移用户并建立源 user_id -> 目标 user_id 映射，避免与目标库既有 admin（含青桔通行证）撞用户名唯一键。
	userState, err := migrateUsersWithMap(ctx, src, txMgr, fallbackArgon2Hash, opts.MergeUsers, opts.OwnerUsername)
	if err != nil {
		return Report{}, err
	}
	report.MigratedUsers = userState.migrated
	report.MergedUsers = userState.merged

	// 2. 迁移团队与团队成员（按 userIDMap 重写成员外键并跳过悬空引用）。
	validTeams, migratedTeams, err := migrateTeamsFromSource(ctx, src, txMgr)
	if err != nil {
		return Report{}, err
	}
	report.MigratedTeams = migratedTeams

	migratedMembers, err := migrateTeamMembersFromSource(ctx, src, txMgr, validTeams, userState.idMap)
	if err != nil {
		return Report{}, err
	}
	report.MigratedTeamMembers = migratedMembers

	// 3. 迁移站点（按 --website-ids 过滤、重写归属用户与悬空团队外键）。
	siteState, err := migrateWebsitesFromSource(ctx, src, txMgr, tz, opts.WebsiteIDs, userState, validTeams)
	if err != nil {
		return Report{}, err
	}
	report.MigratedWebsites = siteState.migrated

	// 4. 迁移原版 Umami v3 扩展业务资产（短链、追踪像素、分段/群组与自定义看板）。
	migratedLinks, migratedPixels, err := migrateLinksFromSource(ctx, src, txMgr, userState, siteState)
	if err != nil {
		return Report{}, err
	}
	report.MigratedLinks = migratedLinks
	report.MigratedPixels = migratedPixels

	migratedSegments, err := migrateSegmentsFromSource(ctx, src, txMgr, opts.WebsiteIDs, userState, siteState)
	if err != nil {
		return Report{}, err
	}
	report.MigratedSegments = migratedSegments

	migratedBoards, err := migrateBoardsFromSource(ctx, src, txMgr, userState, siteState)
	if err != nil {
		return Report{}, err
	}
	report.MigratedBoards = migratedBoards

	// 5. 流式分批迁移核心事件（UTF-8 安全截断、省市地理字段、event_data JSONB 与断点续传）。
	filter := EventFilter{
		WebsiteIDs: opts.WebsiteIDs,
		Since:      opts.Since,
		Until:      opts.Until,
	}
	flusher := eventcmd.NewFlushEvents(txMgr, eventrepo.NewEventRepo())
	evRes, err := migrateEventsFromSource(ctx, src, dstPool, flusher, batchSize, filter, siteState.validSites, opts.CheckpointFile)
	if err != nil {
		return Report{}, err
	}
	report.ResumedFromCheckpoint = evRes.resumed
	report.MigratedEvents = evRes.migrated
	report.SkippedExistingEvents = evRes.skippedExisting
	report.SkippedOrphanEvents = evRes.skippedOrphan

	// 6. 推进 analytics.rollup 全时区精确 Roaring Bitmap 汇总。
	if !opts.SkipRollup && evRes.migrated > 0 {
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

	// 7. 源/目标站点级自动对账核验（PV、自定义事件与去重会话数）。
	if opts.Verify {
		stats, passed, vErr := reconcileMigratedEvents(ctx, src, dstPool, filter, siteState.validSites)
		if vErr != nil {
			return Report{}, vErr
		}
		report.VerifyExecuted = true
		report.VerifyPassed = passed
		report.Verification = stats
	}

	report.FinishedAt = time.Now().UTC()
	return report, nil
}

type userMigrationState struct {
	idMap           map[uuid.UUID]uuid.UUID
	overrideOwnerID uuid.UUID
	fallbackOwnerID uuid.UUID
	migrated        int64
	merged          int64
}

func (u userMigrationState) resolveOwner(srcUserID *uuid.UUID) uuid.UUID {
	if u.overrideOwnerID != uuid.Nil {
		return u.overrideOwnerID
	}
	if srcUserID != nil {
		if mapped, ok := u.idMap[*srcUserID]; ok {
			return mapped
		}
	}
	return u.fallbackOwnerID
}

func migrateUsersWithMap(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	fallbackArgon2Hash string,
	mergeUsers bool,
	ownerUsername string,
) (userMigrationState, error) {
	srcUsers, err := src.ListUsers(ctx)
	if err != nil {
		return userMigrationState{}, err
	}

	state := userMigrationState{
		idMap: make(map[uuid.UUID]uuid.UUID, len(srcUsers)),
	}

	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}

		// 读取目标库已有用户，支撑重名合并与 --owner-username 校验。
		existingByID := make(map[uuid.UUID]string)
		existingByName := make(map[string]uuid.UUID)
		rows, qErr := tx.Query(txCtx, `SELECT id, username, role, disabled FROM iam_users ORDER BY created_at ASC`)
		if qErr != nil {
			return fmt.Errorf("read existing target iam_users: %w", qErr)
		}
		for rows.Next() {
			var (
				id       uuid.UUID
				uname    string
				role     string
				disabled bool
			)
			if sErr := rows.Scan(&id, &uname, &role, &disabled); sErr != nil {
				rows.Close()
				return fmt.Errorf("scan existing target user: %w", sErr)
			}
			existingByID[id] = uname
			existingByName[strings.ToLower(strings.TrimSpace(uname))] = id
			if state.fallbackOwnerID == uuid.Nil || (role == "admin" && !disabled) {
				state.fallbackOwnerID = id
			}
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return rErr
		}
		rows.Close()

		if targetOwner := strings.TrimSpace(ownerUsername); targetOwner != "" {
			id, ok := existingByName[strings.ToLower(targetOwner)]
			if !ok {
				return fmt.Errorf("owner-username %q does not exist in target iam_users", targetOwner)
			}
			state.overrideOwnerID = id
			state.fallbackOwnerID = id
		}

		for _, u := range srcUsers {
			if _, sameID := existingByID[u.ID]; sameID {
				state.idMap[u.ID] = u.ID
				continue
			}

			normName := strings.TrimSpace(u.Username)
			lowerName := strings.ToLower(normName)
			if existingID, nameTaken := existingByName[lowerName]; nameTaken {
				if mergeUsers {
					// 同名用户自动复用目标既有账号，完整保留目标口令与青桔通行证绑定。
					state.idMap[u.ID] = existingID
					state.merged++
					continue
				}
				// 未开启合并时追加短后缀避免违反 iam_users.username 唯一键。
				suffix := strings.ReplaceAll(u.ID.String(), "-", "")[:6]
				normName = clampUTF8(normName, 56) + "_" + suffix
				lowerName = strings.ToLower(normName)
			}
			if normName == "" {
				normName = "umami_" + strings.ReplaceAll(u.ID.String(), "-", "")[:10]
				lowerName = strings.ToLower(normName)
			}

			passHash := fallbackArgon2Hash
			if strings.HasPrefix(u.RawPassword, "$argon2id$") {
				passHash = u.RawPassword
			}
			role := mapUserRole(u.Role)
			dispName := clampUTF8(strings.TrimSpace(u.DisplayName), 120)

			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_users (id, username, password_hash, role, disabled, display_name, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				ON CONFLICT (id) DO NOTHING
			`, u.ID, normName, passHash, role, u.Disabled, dispName, u.CreatedAt, u.UpdatedAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_users %s: %w", normName, execErr)
			}
			state.idMap[u.ID] = u.ID
			existingByID[u.ID] = normName
			existingByName[lowerName] = u.ID
			if state.fallbackOwnerID == uuid.Nil || (role == "admin" && !u.Disabled) {
				state.fallbackOwnerID = u.ID
			}
			state.migrated += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return userMigrationState{}, err
	}
	return state, nil
}

func migrateTeamsFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
) (map[uuid.UUID]bool, int64, error) {
	teams, err := src.ListTeams(ctx)
	if err != nil {
		return nil, 0, err
	}
	validTeams := make(map[uuid.UUID]bool)
	var inserted int64

	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		// 预先加载目标库既有团队与邀请码集合，避免 access_code 唯一键冲突。
		usedCodes := make(map[string]bool)
		rows, qErr := tx.Query(txCtx, `SELECT id, COALESCE(access_code, '') FROM iam_teams`)
		if qErr != nil {
			return fmt.Errorf("read existing target iam_teams: %w", qErr)
		}
		for rows.Next() {
			var id uuid.UUID
			var code string
			if sErr := rows.Scan(&id, &code); sErr != nil {
				rows.Close()
				return sErr
			}
			validTeams[id] = true
			if code != "" {
				usedCodes[code] = true
			}
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return rErr
		}
		rows.Close()

		for _, t := range teams {
			var code any
			trimmedCode := strings.TrimSpace(t.AccessCode)
			if trimmedCode != "" && !usedCodes[trimmedCode] {
				code = trimmedCode
				usedCodes[trimmedCode] = true
			}
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_teams (id, name, access_code, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (id) DO NOTHING
			`, t.ID, clampUTF8(t.Name, 120), code, t.CreatedAt, t.UpdatedAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_teams %s: %w", t.ID, execErr)
			}
			validTeams[t.ID] = true
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return nil, 0, err
	}
	return validTeams, inserted, nil
}

func migrateTeamMembersFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	validTeams map[uuid.UUID]bool,
	userIDMap map[uuid.UUID]uuid.UUID,
) (int64, error) {
	members, err := src.ListTeamMembers(ctx)
	if err != nil {
		return 0, err
	}
	if len(members) == 0 {
		return 0, nil
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, m := range members {
			if !validTeams[m.TeamID] {
				continue
			}
			targetUID, ok := userIDMap[m.UserID]
			if !ok {
				continue
			}
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO iam_team_members (id, team_id, user_id, role, created_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (team_id, user_id) DO NOTHING
			`, m.ID, m.TeamID, targetUID, mapTeamRole(m.Role), m.CreatedAt)
			if execErr != nil {
				return fmt.Errorf("insert iam_team_members %s: %w", m.ID, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

type siteMigrationState struct {
	validSites         map[uuid.UUID]bool
	ownerDefaultSite   map[uuid.UUID]uuid.UUID
	globalFallbackSite uuid.UUID
	migrated           int64
}

func (s siteMigrationState) resolveWebsite(srcSiteID *uuid.UUID, ownerID uuid.UUID) (uuid.UUID, bool) {
	if srcSiteID != nil && s.validSites[*srcSiteID] {
		return *srcSiteID, true
	}
	if siteID, ok := s.ownerDefaultSite[ownerID]; ok {
		return siteID, true
	}
	if s.globalFallbackSite != uuid.Nil {
		return s.globalFallbackSite, true
	}
	return uuid.Nil, false
}

func migrateWebsitesFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	defaultTZ string,
	websiteIDs []uuid.UUID,
	userState userMigrationState,
	validTeams map[uuid.UUID]bool,
) (siteMigrationState, error) {
	sites, err := src.ListWebsites(ctx, websiteIDs)
	if err != nil {
		return siteMigrationState{}, err
	}

	state := siteMigrationState{
		validSites:       make(map[uuid.UUID]bool, len(sites)),
		ownerDefaultSite: make(map[uuid.UUID]uuid.UUID),
	}

	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}

		// 加载目标库已占用的 share_id，防止不同站点 share_id 冲突中断迁移。
		usedShares := make(map[string]uuid.UUID)
		rows, qErr := tx.Query(txCtx, `SELECT id, user_id, COALESCE(share_id, '') FROM workspace_websites`)
		if qErr != nil {
			return fmt.Errorf("read existing target workspace_websites: %w", qErr)
		}
		for rows.Next() {
			var id, uid uuid.UUID
			var share string
			if sErr := rows.Scan(&id, &uid, &share); sErr != nil {
				rows.Close()
				return sErr
			}
			if len(websiteIDs) == 0 {
				state.validSites[id] = true
			}
			if _, ok := state.ownerDefaultSite[uid]; !ok {
				state.ownerDefaultSite[uid] = id
			}
			if state.globalFallbackSite == uuid.Nil {
				state.globalFallbackSite = id
			}
			if share != "" {
				usedShares[share] = id
			}
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return rErr
		}
		rows.Close()

		for _, s := range sites {
			ownerID := userState.resolveOwner(s.UserID)
			if ownerID == uuid.Nil {
				return fmt.Errorf("website %s has no owner user_id and no fallback user in target", s.ID)
			}
			var teamID *uuid.UUID
			if s.TeamID != nil && validTeams[*s.TeamID] {
				tid := *s.TeamID
				teamID = &tid
			}
			domain := clampUTF8(strings.TrimSpace(s.Domain), 255)
			if domain == "" {
				domain = "migrated.local"
			}
			var shareID *string
			if trimmedShare := strings.TrimSpace(s.ShareID); trimmedShare != "" {
				if holder, taken := usedShares[trimmedShare]; !taken || holder == s.ID {
					sh := clampUTF8(trimmedShare, 64)
					shareID = &sh
					usedShares[sh] = s.ID
				}
			}

			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO workspace_websites (
					id, user_id, team_id, name, domain, share_id, report_timezone,
					reset_at, created_at, updated_at, deleted_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (id) DO NOTHING
			`, s.ID, ownerID, teamID, clampUTF8(s.Name, 120), domain, shareID, defaultTZ, s.ResetAt, s.CreatedAt, s.UpdatedAt, s.DeletedAt)
			if execErr != nil {
				return fmt.Errorf("insert workspace_websites %s: %w", s.ID, execErr)
			}
			state.validSites[s.ID] = true
			if _, ok := state.ownerDefaultSite[ownerID]; !ok {
				state.ownerDefaultSite[ownerID] = s.ID
			}
			if state.globalFallbackSite == uuid.Nil {
				state.globalFallbackSite = s.ID
			}
			state.migrated += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return siteMigrationState{}, err
	}
	return state, nil
}

func migrateLinksFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	userState userMigrationState,
	siteState siteMigrationState,
) (int64, int64, error) {
	items, err := src.ListLinks(ctx)
	if err != nil || len(items) == 0 {
		return 0, 0, err
	}

	var migratedLinks, migratedPixels int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		usedSlugs := make(map[string]uuid.UUID)
		rows, qErr := tx.Query(txCtx, `SELECT id, slug FROM workspace_links`)
		if qErr != nil {
			return fmt.Errorf("read existing workspace_links: %w", qErr)
		}
		for rows.Next() {
			var id uuid.UUID
			var slug string
			if sErr := rows.Scan(&id, &slug); sErr != nil {
				rows.Close()
				return sErr
			}
			usedSlugs[slug] = id
		}
		if rErr := rows.Err(); rErr != nil {
			rows.Close()
			return rErr
		}
		rows.Close()

		for _, item := range items {
			ownerID := userState.resolveOwner(item.UserID)
			if ownerID == uuid.Nil {
				continue
			}
			siteID, ok := siteState.resolveWebsite(item.WebsiteID, ownerID)
			if !ok {
				continue
			}
			slug := clampUTF8(strings.TrimSpace(item.Slug), 64)
			if slug == "" {
				slug = strings.ReplaceAll(item.ID.String(), "-", "")[:10]
			}
			if holder, taken := usedSlugs[slug]; taken && holder != item.ID {
				slug = clampUTF8(slug, 55) + "-" + strings.ReplaceAll(item.ID.String(), "-", "")[:6]
			}
			name := clampUTF8(strings.TrimSpace(item.Name), 120)
			if name == "" {
				name = slug
			}
			targetURL := clampUTF8(strings.TrimSpace(item.TargetURL), 2048)

			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO workspace_links (
					id, website_id, kind, name, slug, target_url, enabled, hit_count, created_by, created_at, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, TRUE, 0, $7, $8, $9)
				ON CONFLICT (id) DO NOTHING
			`, item.ID, siteID, item.Kind, name, slug, targetURL, ownerID, item.CreatedAt, item.UpdatedAt)
			if execErr != nil {
				return fmt.Errorf("insert workspace_links %s: %w", item.ID, execErr)
			}
			usedSlugs[slug] = item.ID
			if item.Kind == "pixel" {
				migratedPixels += tag.RowsAffected()
			} else {
				migratedLinks += tag.RowsAffected()
			}
		}
		return nil
	}); err != nil {
		return 0, 0, err
	}
	return migratedLinks, migratedPixels, nil
}

func migrateSegmentsFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	websiteIDs []uuid.UUID,
	userState userMigrationState,
	siteState siteMigrationState,
) (int64, error) {
	items, err := src.ListSegments(ctx, websiteIDs)
	if err != nil || len(items) == 0 {
		return 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		ownerID := userState.resolveOwner(nil)
		if ownerID == uuid.Nil {
			return nil
		}
		for _, seg := range items {
			if !siteState.validSites[seg.WebsiteID] {
				continue
			}
			kind := "segment"
			if strings.EqualFold(strings.TrimSpace(seg.Kind), "cohort") {
				kind = "cohort"
			}
			name := clampUTF8(strings.TrimSpace(seg.Name), 100)
			if name == "" {
				name = "migrated-" + strings.ReplaceAll(seg.ID.String(), "-", "")[:8]
			}
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO workspace_segments (
					id, website_id, created_by, kind, name, parameters, created_at, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8)
				ON CONFLICT (id) DO NOTHING
			`, seg.ID, seg.WebsiteID, ownerID, kind, name, string(seg.Parameters), seg.CreatedAt, seg.UpdatedAt)
			if execErr != nil {
				return fmt.Errorf("insert workspace_segments %s: %w", seg.ID, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

func migrateBoardsFromSource(
	ctx context.Context,
	src SourceReader,
	txMgr database.TransactionManager,
	userState userMigrationState,
	siteState siteMigrationState,
) (int64, error) {
	items, err := src.ListBoards(ctx)
	if err != nil || len(items) == 0 {
		return 0, err
	}

	var inserted int64
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, err := database.MustTx(txCtx)
		if err != nil {
			return err
		}
		for _, b := range items {
			ownerID := userState.resolveOwner(b.UserID)
			if ownerID == uuid.Nil {
				continue
			}
			siteID, ok := siteState.resolveWebsite(b.WebsiteID, ownerID)
			if !ok {
				continue
			}
			name := clampUTF8(strings.TrimSpace(b.Name), 120)
			if name == "" {
				name = "迁移看板"
			}
			tag, execErr := tx.Exec(txCtx, `
				INSERT INTO workspace_boards (
					id, website_id, name, description, widgets, created_by, created_at, updated_at
				) VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
				ON CONFLICT (id) DO NOTHING
			`, b.ID, siteID, name, clampUTF8(strings.TrimSpace(b.Description), 500), string(b.Widgets), ownerID, b.CreatedAt, b.UpdatedAt)
			if execErr != nil {
				return fmt.Errorf("insert workspace_boards %s: %w", b.ID, execErr)
			}
			inserted += tag.RowsAffected()
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return inserted, nil
}

type eventMigrationResult struct {
	resumed         bool
	migrated        int64
	skippedExisting int64
	skippedOrphan   int64
}

type offsetResumableSource interface {
	SetResumeOffset(offset int64)
	StreamOffset() int64
}

func migrateEventsFromSource(
	ctx context.Context,
	src SourceReader,
	dst *pgxpool.Pool,
	flusher *eventcmd.FlushEvents,
	batchSize int,
	filter EventFilter,
	validSites map[uuid.UUID]bool,
	checkpointFile string,
) (eventMigrationResult, error) {
	var (
		cursorTime = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
		cursorID   = uuid.Nil
		res        eventMigrationResult
	)

	if cp, loaded, err := loadCheckpoint(checkpointFile); err != nil {
		return res, err
	} else if loaded {
		cursorTime = cp.CursorTime.UTC()
		cursorID = cp.CursorID
		res.resumed = true
		if rs, ok := src.(offsetResumableSource); ok && cp.DumpEventOffset > 0 {
			rs.SetResumeOffset(cp.DumpEventOffset)
		}
		slog.Info("resuming event migration from checkpoint",
			"checkpoint_file", checkpointFile,
			"cursor_time", cursorTime.Format(time.RFC3339),
			"cursor_id", cursorID.String(),
			"dump_event_offset", cp.DumpEventOffset,
		)
	}

	batchNo := 0
	for {
		rawBatch, err := src.ReadEventBatch(ctx, cursorTime, cursorID, batchSize, filter)
		if err != nil {
			return res, err
		}
		if len(rawBatch) == 0 {
			break
		}
		batchNo++

		normalized := make([]eventdomain.NormalizedEvent, 0, len(rawBatch))
		for _, srcEv := range rawBatch {
			cursorTime = srcEv.CreatedAt.UTC()
			cursorID = srcEv.EventID

			if !validSites[srcEv.WebsiteID] {
				res.skippedOrphan++
				continue
			}

			var visitID uuid.UUID
			if srcEv.VisitID != nil && *srcEv.VisitID != uuid.Nil {
				visitID = *srcEv.VisitID
			} else {
				visitID = eventdomain.DeriveVisitID(srcEv.SessionID, cursorTime)
			}
			evType := srcEv.EventType
			if evType != eventdomain.EventTypeCustom {
				evType = eventdomain.EventTypePageview
			}
			urlPath := clampUTF8(srcEv.URLPath, 500)
			if urlPath == "" {
				urlPath = "/"
			}

			normalized = append(normalized, eventdomain.NormalizedEvent{
				EventID:        srcEv.EventID,
				WebsiteID:      srcEv.WebsiteID,
				SaltPeriod:     eventdomain.MonthSaltPeriod(cursorTime),
				SessionID:      srcEv.SessionID,
				VisitID:        visitID,
				EventType:      evType,
				URLPath:        urlPath,
				URLQuery:       clampUTF8(srcEv.URLQuery, 500),
				ReferrerPath:   clampUTF8(srcEv.ReferrerPath, 500),
				ReferrerQuery:  clampUTF8(srcEv.ReferrerQuery, 500),
				ReferrerDomain: clampUTF8(srcEv.ReferrerDomain, 500),
				PageTitle:      clampUTF8(srcEv.PageTitle, 500),
				Hostname:       clampUTF8(srcEv.Hostname, 100),
				Browser:        clampUTF8(srcEv.Browser, 40),
				OS:             clampUTF8(srcEv.OS, 40),
				Device:         clampUTF8(srcEv.Device, 20),
				Screen:         clampUTF8(srcEv.Screen, 20),
				Language:       clampUTF8(srcEv.Language, 35),
				Country:        clampCountry(srcEv.Country),
				Region:         clampUTF8(strings.TrimSpace(srcEv.Region), 100),
				City:           clampUTF8(strings.TrimSpace(srcEv.City), 100),
				UTMSource:      clampUTF8(srcEv.UTMSource, 255),
				UTMMedium:      clampUTF8(srcEv.UTMMedium, 255),
				UTMCampaign:    clampUTF8(srcEv.UTMCampaign, 255),
				EventName:      clampUTF8(srcEv.EventName, 50),
				Props:          srcEv.Props,
				CreatedAt:      cursorTime,
			})
		}

		// 幂等去重：过滤目标库已存在的 event_id，确保无断点文件或重跑时不产生主键冲突与重复汇总计数。
		if len(normalized) > 0 {
			existing, err := findExistingEventIDs(ctx, dst, normalized)
			if err != nil {
				return res, err
			}
			toWrite := make([]eventdomain.NormalizedEvent, 0, len(normalized))
			for _, ev := range normalized {
				if existing[ev.EventID] {
					res.skippedExisting++
					continue
				}
				toWrite = append(toWrite, ev)
			}
			if len(toWrite) > 0 {
				n, err := flusher.Handle(ctx, toWrite)
				if err != nil {
					return res, fmt.Errorf("flush migrated events batch %d: %w", batchNo, err)
				}
				res.migrated += n
			}
		}

		if checkpointFile != "" {
			cp := Checkpoint{
				SourceDialect:  src.Schema().Dialect,
				CursorTime:     cursorTime,
				CursorID:       cursorID,
				MigratedEvents: res.migrated,
				SkippedEvents:  res.skippedExisting,
			}
			if rs, ok := src.(offsetResumableSource); ok {
				cp.DumpEventOffset = rs.StreamOffset()
			}
			if err := saveCheckpointAtomic(checkpointFile, cp); err != nil {
				return res, err
			}
		}

		if batchNo == 1 || batchNo%10 == 0 || len(rawBatch) < batchSize {
			slog.Info("migrated events batch",
				"batch", batchNo,
				"migrated_total", res.migrated,
				"skipped_existing", res.skippedExisting,
				"cursor_time", cursorTime.Format(time.RFC3339),
			)
		}
		if len(rawBatch) < batchSize {
			break
		}
	}

	return res, nil
}

func reconcileMigratedEvents(
	ctx context.Context,
	src SourceReader,
	dst *pgxpool.Pool,
	filter EventFilter,
	validSites map[uuid.UUID]bool,
) ([]WebsiteVerifyStats, bool, error) {
	srcCounts, err := src.VerifyWebsiteCounts(ctx, filter)
	if err != nil {
		return nil, false, err
	}

	whereSQL, args := buildPGEventFilterWhere(filter, 1, "")
	dstQ := `
		SELECT
			website_id,
			COUNT(*)::bigint,
			COALESCE(SUM(CASE WHEN event_type <> 2 THEN 1 ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN event_type = 2 THEN 1 ELSE 0 END), 0)::bigint,
			COUNT(DISTINCT session_id)::bigint
		FROM ingest_website_events
	`
	if whereSQL != "" {
		dstQ += ` WHERE ` + whereSQL
	}
	dstQ += ` GROUP BY website_id`

	rows, err := dst.Query(ctx, dstQ, args...)
	if err != nil {
		return nil, false, fmt.Errorf("verify target website counts: %w", err)
	}
	defer rows.Close()

	dstCounts := make(map[uuid.UUID]VerifyCountRow)
	for rows.Next() {
		var row VerifyCountRow
		if err := rows.Scan(&row.WebsiteID, &row.TotalEvents, &row.Pageviews, &row.CustomEvents, &row.DistinctSessions); err != nil {
			return nil, false, fmt.Errorf("scan target verify counts: %w", err)
		}
		dstCounts[row.WebsiteID] = row
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	siteIDs := make([]uuid.UUID, 0, len(validSites))
	for id := range validSites {
		siteIDs = append(siteIDs, id)
	}
	sort.Slice(siteIDs, func(i, j int) bool {
		return siteIDs[i].String() < siteIDs[j].String()
	})

	allPassed := true
	stats := make([]WebsiteVerifyStats, 0, len(siteIDs))
	for _, siteID := range siteIDs {
		sc := srcCounts[siteID]
		dc := dstCounts[siteID]
		item := WebsiteVerifyStats{
			WebsiteID:       siteID,
			SourceEvents:    sc.TotalEvents,
			TargetEvents:    dc.TotalEvents,
			SourcePageviews: sc.Pageviews,
			TargetPageviews: dc.Pageviews,
			SourceCustom:    sc.CustomEvents,
			TargetCustom:    dc.CustomEvents,
			SourceSessions:  sc.DistinctSessions,
			TargetSessions:  dc.DistinctSessions,
		}
		if sc.TotalEvents == dc.TotalEvents &&
			sc.Pageviews == dc.Pageviews &&
			sc.CustomEvents == dc.CustomEvents &&
			sc.DistinctSessions == dc.DistinctSessions {
			item.ExactMatch = true
		} else if dc.TotalEvents >= sc.TotalEvents &&
			dc.Pageviews >= sc.Pageviews &&
			dc.CustomEvents >= sc.CustomEvents &&
			dc.DistinctSessions >= sc.DistinctSessions {
			// 若目标库原本已有增量实时事件，允许目标计数大于源库并标记说明。
			item.ExactMatch = false
			item.MismatchReason = "target contains additional events beyond source window"
			allPassed = false
		} else {
			item.ExactMatch = false
			item.MismatchReason = "target event or session count is lower than source"
			allPassed = false
		}
		stats = append(stats, item)
	}
	return stats, allPassed, nil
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

func marshalEventPropsMap(grouped map[uuid.UUID]map[string]any) map[uuid.UUID]json.RawMessage {
	out := make(map[uuid.UUID]json.RawMessage, len(grouped))
	for evID, kv := range grouped {
		raw, err := json.Marshal(kv)
		if err == nil && len(raw) <= 8192 {
			out[evID] = json.RawMessage(raw)
		}
	}
	return out
}

func normalizeSegmentParametersJSON(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
			return json.RawMessage(trimmed)
		}
	}
	wrapped, _ := json.Marshal(map[string]any{
		"filters":      []any{},
		"legacy_value": trimmed,
	})
	return json.RawMessage(wrapped)
}

func normalizeBoardWidgetsJSON(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		var arr []any
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil && arr != nil {
			return json.RawMessage(trimmed)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && obj != nil {
			if widgets, ok := obj["widgets"]; ok {
				if encoded, mErr := json.Marshal(widgets); mErr == nil {
					var innerArr []any
					if json.Unmarshal(encoded, &innerArr) == nil && innerArr != nil {
						return json.RawMessage(encoded)
					}
				}
			}
		}
	}
	return json.RawMessage(`[]`)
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

// clampUTF8 按合法 UTF-8 字符（rune）边界截断至最大字符数，并清洗非法 UTF-8 字节与 NUL 字符，
// 防止 PostgreSQL 写入多字节中文标题或 URL 时触发 22021 invalid byte sequence 错误。
func clampUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

func clampCountry(raw string) string {
	c := strings.ToUpper(strings.TrimSpace(raw))
	if len(c) != 2 {
		return ""
	}
	return c
}
