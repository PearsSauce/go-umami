package golden_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	fxapp "umami-go/cmd/fx"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	authndomain "umami-go/internal/iam/authn/domain"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	settingsdomain "umami-go/internal/platform/settings/domain"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// TestP1RetentionGCAdvisoryLockMutualExclusionPG18 实库验证：
// 1. 另一节点持锁期间保留期 GC 返回 LockSkipped=true 且不阻塞、不误删；
// 2. 持锁释放后下一轮正常抢锁执行并在结束后释放，不向连接池泄漏会话级锁。
func TestP1RetentionGCAdvisoryLockMutualExclusionPG18(t *testing.T) {
	_, txMgr, cleanup := openP0TestSchema(t, "p1_gc_lock")
	defer cleanup()

	ctx := context.Background()
	evRepo := eventrepo.NewEventRepo()
	tRepo := telerepo.NewTelemetryRepo()
	vRepo := vitalsrepo.NewVitalsRepo()
	rRepo := rolluprepo.NewRollupRepo()
	sRepo := authnrepo.NewSessionRepo()
	lRepo := linkrepo.NewLinkRepo()

	purger := fxapp.NewProductionRetentionPurgerAdapter(txMgr, txMgr, evRepo, tRepo, vRepo, rRepo, sRepo, lRepo)
	policy := settingsdomain.BuildRetentionPolicy(settingsdomain.DefaultRuntimeSettings(), time.Now().UTC())

	// 模拟另一个副本已抢占保留期 GC 分布式锁。
	releaseExternal, acquired, err := txMgr.TryAcquire(ctx, "umami.platform.retention_gc")
	if err != nil || !acquired {
		t.Fatalf("expected external advisory lock acquired, got acquired=%v err=%v", acquired, err)
	}
	defer releaseExternal()

	repSkipped, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("locked GC run should skip gracefully without error, got %v", err)
	}
	if !repSkipped.LockSkipped {
		t.Fatalf("expected LockSkipped=true while external lock held, got %+v", repSkipped)
	}

	// 释放外部锁后，保留期 GC 正常获取锁并释放，后续再次 TryAcquire 必须成功。
	releaseExternal()
	repDone, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil || repDone.LockSkipped {
		t.Fatalf("expected GC run to acquire lock after release, got rep=%+v err=%v", repDone, err)
	}

	releaseCheck, reacquired, err := txMgr.TryAcquire(ctx, "umami.platform.retention_gc")
	if err != nil || !reacquired {
		t.Fatalf("expected advisory lock released cleanly after GC, got reacquired=%v err=%v", reacquired, err)
	}
	releaseCheck()
}

// TestP1RetentionGCAuxiliaryTablesCleanupAndAuditFloorPG18 实库验证：
// 1. 保留期 GC 同步清理超期 iam_sessions、iam_auth_audit 与 workspace_link_hits；
// 2. 即使明细保留期设为 7 天，认证审计仍遵守 30 天安全溯源保底，不误删 15 天内审计记录；
// 3. 清理过期 link_hits 明细后 workspace_links.hit_count 累计总计数完整保留。
func TestP1RetentionGCAuxiliaryTablesCleanupAndAuditFloorPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p1_aux_gc")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	tRepo := teamrepo.NewTeamRepo()
	evRepo := eventrepo.NewEventRepo()
	teleRepo := telerepo.NewTelemetryRepo()
	vRepo := vitalsrepo.NewVitalsRepo()
	rRepo := rolluprepo.NewRollupRepo()
	sRepo := authnrepo.NewSessionRepo()
	lRepo := linkrepo.NewLinkRepo()

	ownerID, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "aux_gc_owner", "aux.example.com", "UTC")
	now := time.Now().UTC()
	old45d := now.AddDate(0, 0, -45)
	mid15d := now.AddDate(0, 0, -15)
	fresh2d := now.AddDate(0, 0, -2)

	// 写入 1 条 45 天前过期会话、1 条活跃会话、2 条认证审计（45 天前与 15 天前）。
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		if err := sRepo.CreateSession(txCtx, authndomain.SessionRecord{
			SessionNo:   "sess-expired-45d",
			PrincipalID: ownerID,
			ClientID:    "console",
			RefreshHash: "hash-old",
			ExpiresAt:   old45d,
			Now:         old45d.AddDate(0, 0, -7),
		}); err != nil {
			return err
		}
		if err := sRepo.CreateSession(txCtx, authndomain.SessionRecord{
			SessionNo:   "sess-active-live",
			PrincipalID: ownerID,
			ClientID:    "console",
			RefreshHash: "hash-live",
			ExpiresAt:   now.AddDate(0, 0, 7),
			Now:         now,
		}); err != nil {
			return err
		}
		if err := sRepo.RecordAttempt(txCtx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    &ownerID,
			IdentifierHash: "idhash-1",
			Action:         "login",
			Outcome:        "success",
			CreatedAt:      old45d,
		}); err != nil {
			return err
		}
		return sRepo.RecordAttempt(txCtx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    &ownerID,
			IdentifierHash: "idhash-2",
			Action:         "login",
			Outcome:        "failed",
			CreatedAt:      mid15d,
		})
	}); err != nil {
		t.Fatal(err)
	}

	// 写入 1 条短链（累计 hit_count=10）及 2 条命中明细（45 天前与 2 天前）。
	manageLinks := linkcmd.NewManageLinks(txMgr, fxapp.NewLinkWebsitePermissionAdapter(wRepo, tRepo), lRepo)
	linkItem, err := manageLinks.HandleCreateLink(ctx, linkcmd.CreateLinkInput{
		ActorID:   ownerID,
		WebsiteID: siteID,
		Kind:      linkdomain.KindLink,
		Name:      "留存测试短链",
		Slug:      "aux-gc-link",
		TargetURL: "https://umami.is/docs",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		if err := lRepo.IncrementLinkHitCountBy(txCtx, linkItem.ID, 10); err != nil {
			return err
		}
		_, err := lRepo.CopyLinkHits(txCtx, []linkdomain.LinkHit{
			{ID: idgen.MustNewV7(), LinkID: linkItem.ID, WebsiteID: siteID, ReferrerDomain: "old.example.com", CreatedAt: old45d},
			{ID: idgen.MustNewV7(), LinkID: linkItem.ID, WebsiteID: siteID, ReferrerDomain: "new.example.com", CreatedAt: fresh2d},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	cfg := settingsdomain.DefaultRuntimeSettings()
	cfg.DefaultDataRetentionDays = 7
	policy := settingsdomain.BuildRetentionPolicy(cfg, now)

	purger := fxapp.NewProductionRetentionPurgerAdapter(txMgr, txMgr, evRepo, teleRepo, vRepo, rRepo, sRepo, lRepo)
	preview, err := purger.PreviewRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.AuthSessionsToDelete != 1 || preview.AuthAuditsToDelete != 1 || preview.LinkHitsToDelete != 1 {
		t.Fatalf("unexpected auxiliary preview counts: %+v", preview)
	}

	report, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("purge failed: %v", err)
	}
	if report.AuthSessionsDeleted != 1 || report.AuthAuditsDeleted != 1 || report.LinkHitsDeleted != 1 {
		t.Fatalf("unexpected auxiliary deleted counts: %+v", report)
	}

	var remainSess, remainAudit, remainHits, hitCount int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_sessions`).Scan(&remainSess); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_auth_audit`).Scan(&remainAudit); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_link_hits WHERE link_id = $1`, linkItem.ID).Scan(&remainHits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT hit_count FROM workspace_links WHERE id = $1`, linkItem.ID).Scan(&hitCount); err != nil {
		t.Fatal(err)
	}
	if remainSess != 1 || remainAudit != 1 || remainHits != 1 || hitCount != 10 {
		t.Fatalf("expected remaining sess=1 audit=1 hits=1 hit_count=10, got %d/%d/%d/%d", remainSess, remainAudit, remainHits, hitCount)
	}
}

// TestP1ResolveSessionSeqsUNNESTBatchAndHypertableDDLPG18 实库验证：
// 1. ResolveSessionSeqs 经单次 UNNEST 批插为 250 个新会话分配唯一连续序号，并兼容重叠批次与新增批次；
// 2. 超表条件迁移后 ingest_web_vitals 与 ingest_error_events 主键包含分区时间列，且在裸 PG18 下 DropHypertableChunks 优雅返回 0。
func TestP1ResolveSessionSeqsUNNESTBatchAndHypertableDDLPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p1_unnest_ts")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	evRepo := eventrepo.NewEventRepo()

	_, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "unnest_owner", "unnest.example.com", "UTC")
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(wRepo))

	now := time.Now().UTC().Truncate(time.Second)
	saltPeriod := eventdomain.MonthSaltPeriod(now)
	sessions := make([]uuid.UUID, 300)
	for i := range sessions {
		sessions[i] = uuid.New()
	}

	batch1 := make([]eventdomain.NormalizedEvent, 250)
	for i := 0; i < 250; i++ {
		batch1[i] = eventdomain.NormalizedEvent{
			EventID:    idgen.MustNewV7(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  sessions[i],
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    "/batch1",
			CreatedAt:  now,
		}
	}
	n1, err := flushUC.Handle(ctx, batch1)
	if err != nil || n1 != 250 {
		t.Fatalf("first UNNEST batch expected 250 inserted, got n=%d err=%v", n1, err)
	}

	// 第二批包含 50 个已存在会话 + 50 个全新会话，验证幂等复用且序号无空洞、无重复。
	batch2 := make([]eventdomain.NormalizedEvent, 100)
	for i := 0; i < 100; i++ {
		batch2[i] = eventdomain.NormalizedEvent{
			EventID:    idgen.MustNewV7(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  sessions[200+i],
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    "/batch2",
			CreatedAt:  now.Add(time.Second),
		}
	}
	n2, err := flushUC.Handle(ctx, batch2)
	if err != nil || n2 != 100 {
		t.Fatalf("second overlapping UNNEST batch expected 100 inserted, got n=%d err=%v", n2, err)
	}

	var totalMapped, distinctSeqs, maxSeq int64
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(DISTINCT session_seq), COALESCE(MAX(session_seq), 0)
		FROM ingest_session_seq
		WHERE website_id = $1
	`, siteID).Scan(&totalMapped, &distinctSeqs, &maxSeq); err != nil {
		t.Fatal(err)
	}
	if totalMapped != 300 || distinctSeqs != 300 || maxSeq != 300 {
		t.Fatalf("expected 300 contiguous unique session_seqs (max=300), got total=%d distinct=%d max=%d", totalMapped, distinctSeqs, maxSeq)
	}

	// 验证 ingest_web_vitals 与 ingest_error_events 主键已包含分区时间列，且 DropHypertableChunks 在非 TimescaleDB 环境平滑返回 0。
	var vitalsPKCols, errorPKCols string
	if err := pool.QueryRow(ctx, `
		SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		FROM pg_constraint c
		JOIN unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) ON TRUE
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
		WHERE c.conrelid = 'ingest_web_vitals'::regclass AND c.contype = 'p'
	`).Scan(&vitalsPKCols); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		FROM pg_constraint c
		JOIN unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) ON TRUE
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
		WHERE c.conrelid = 'ingest_error_events'::regclass AND c.contype = 'p'
	`).Scan(&errorPKCols); err != nil {
		t.Fatal(err)
	}
	if vitalsPKCols != "website_id,created_at,id" || errorPKCols != "website_id,occurred_at,id" {
		t.Fatalf("unexpected widened hypertable PKs: vitals=%q error=%q", vitalsPKCols, errorPKCols)
	}

	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		tx, mErr := database.MustTx(txCtx)
		if mErr != nil {
			return mErr
		}
		dropped, dErr := database.DropHypertableChunks(txCtx, tx, "ingest_website_events", now.AddDate(0, 0, -30))
		if dErr != nil {
			return dErr
		}
		if dropped != 0 {
			t.Fatalf("expected 0 dropped chunks on non-timescaledb pg18, got %d", dropped)
		}
		return nil
	}); err != nil {
		t.Fatalf("DropHypertableChunks failed: %v", err)
	}
}
