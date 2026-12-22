package golden_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	fxapp "umami-go/cmd/fx"
	overviewquery "umami-go/internal/analytics/overview/application/query"
	overviewdomain "umami-go/internal/analytics/overview/domain"
	overviewrepo "umami-go/internal/analytics/overview/infrastructure/repository"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	rollupdomain "umami-go/internal/analytics/rollup/domain"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	authndomain "umami-go/internal/iam/authn/domain"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	secrepo "umami-go/internal/iam/security/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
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
	secRepo := secrepo.NewSecurityRepo()

	purger := fxapp.NewProductionRetentionPurgerAdapter(txMgr, txMgr, evRepo, tRepo, vRepo, rRepo, sRepo, lRepo, secRepo)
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
// 1. 保留期 GC 同步清理超期 iam_sessions、iam_auth_audit、workspace_link_hits 与 iam_security_stepup_tickets；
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
	secRepo := secrepo.NewSecurityRepo()

	ownerID, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "aux_gc_owner", "aux.example.com", "UTC")
	now := time.Now().UTC()
	old45d := now.AddDate(0, 0, -45)
	mid15d := now.AddDate(0, 0, -15)
	old10d := now.AddDate(0, 0, -10)
	fresh2d := now.AddDate(0, 0, -2)

	// 写入过期与有效会话、认证审计及 Step-Up 二次确认票据。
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
		if err := sRepo.RecordAttempt(txCtx, authndomain.AuthAuditRecord{
			ID:             idgen.MustNewV7(),
			PrincipalID:    &ownerID,
			IdentifierHash: "idhash-2",
			Action:         "login",
			Outcome:        "failed",
			CreatedAt:      mid15d,
		}); err != nil {
			return err
		}
		if err := secRepo.InsertStepUpTicket(txCtx, idgen.MustNewV7(), ownerID, "platform.settings.write", "ticket-old-hash", "totp", old10d, old10d.Add(-10*time.Minute)); err != nil {
			return err
		}
		return secRepo.InsertStepUpTicket(txCtx, idgen.MustNewV7(), ownerID, "platform.settings.write", "ticket-fresh-hash", "totp", fresh2d, fresh2d.Add(-10*time.Minute))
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

	purger := fxapp.NewProductionRetentionPurgerAdapter(txMgr, txMgr, evRepo, teleRepo, vRepo, rRepo, sRepo, lRepo, secRepo)
	preview, err := purger.PreviewRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.AuthSessionsToDelete != 1 || preview.AuthAuditsToDelete != 1 || preview.LinkHitsToDelete != 1 || preview.StepUpTicketsToDelete != 1 {
		t.Fatalf("unexpected auxiliary preview counts: %+v", preview)
	}

	report, err := purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		t.Fatalf("purge failed: %v", err)
	}
	if report.AuthSessionsDeleted != 1 || report.AuthAuditsDeleted != 1 || report.LinkHitsDeleted != 1 || report.StepUpTicketsDeleted != 1 {
		t.Fatalf("unexpected auxiliary deleted counts: %+v", report)
	}

	var remainSess, remainAudit, remainHits, remainStepUp, hitCount int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_sessions`).Scan(&remainSess); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_auth_audit`).Scan(&remainAudit); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM workspace_link_hits WHERE link_id = $1`, linkItem.ID).Scan(&remainHits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM iam_security_stepup_tickets`).Scan(&remainStepUp); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT hit_count FROM workspace_links WHERE id = $1`, linkItem.ID).Scan(&hitCount); err != nil {
		t.Fatal(err)
	}
	if remainSess != 1 || remainAudit != 1 || remainHits != 1 || remainStepUp != 1 || hitCount != 10 {
		t.Fatalf("expected remaining sess=1 audit=1 hits=1 stepup=1 hit_count=10, got %d/%d/%d/%d/%d",
			remainSess, remainAudit, remainHits, remainStepUp, hitCount)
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

// TestP1HighCardinalityDimGuardrailAndExactFallbackPG18 实库验证：
// 1. 单站单小时高基数维度超出上限时，analytics_dim_uv_hourly 严格受限且优先保留高频热值；
// 2. 溢出标记落库至 analytics_dim_hourly_overflow，查询溢出维度（含被丢弃长尾路径）自动回落 RouteHypercoreExact 且 UV/PV 100% 精确；
// 3. 同一小时内未溢出的维度（browser）仍命中高速 RouteUTCHourlySplice 位图路由；
// 4. 后续批次继续更新既有热值并溢出新长尾时行数不突破上限，保留期清理同步回收过期溢出标记。
func TestP1HighCardinalityDimGuardrailAndExactFallbackPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p1_dim_guard")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	tRepo := teamrepo.NewTeamRepo()
	evRepo := eventrepo.NewEventRepo()
	oRepo := overviewrepo.NewOverviewRepo()
	rRepo := rolluprepo.NewRollupRepo().WithDimCardinalityLimits(map[int16]int{
		rollupdomain.DimURLPath: 5,
	})

	ownerID, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "dim_guard_owner", "guard.example.com", "UTC")
	flushUC := eventcmd.NewFlushEvents(txMgr, evRepo).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(wRepo))
	advanceUC := rollupcmd.NewAdvanceWatermarks(txMgr, fxapp.NewIngestBatchSourceAdapter(evRepo), fxapp.NewWebsiteTimezoneAdapter(wRepo), rRepo)
	ovUC := overviewquery.NewGetOverview(txMgr, txMgr, fxapp.NewWebsiteAccessAdapter(wRepo, tRepo), oRepo)

	hourStart := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	saltPeriod := eventdomain.MonthSaltPeriod(hourStart)

	var batch1 []eventdomain.NormalizedEvent
	// 5 个热门路径各 3 个独立访客（15 PV）+ 15 个扫描长尾路径各 1 个访客（15 PV）。
	for h := 1; h <= 5; h++ {
		for u := 0; u < 3; u++ {
			batch1 = append(batch1, eventdomain.NormalizedEvent{
				EventID:    idgen.MustNewV7(),
				WebsiteID:  siteID,
				SaltPeriod: saltPeriod,
				SessionID:  uuid.New(),
				VisitID:    uuid.New(),
				EventType:  eventdomain.EventTypePageview,
				URLPath:    fmt.Sprintf("/hot-%d", h),
				Browser:    "chrome",
				CreatedAt:  hourStart.Add(time.Duration(h*60+u) * time.Second),
			})
		}
	}
	for tail := 1; tail <= 15; tail++ {
		batch1 = append(batch1, eventdomain.NormalizedEvent{
			EventID:    idgen.MustNewV7(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  uuid.New(),
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    fmt.Sprintf("/scan-tail-%02d", tail),
			Browser:    "chrome",
			CreatedAt:  hourStart.Add(time.Duration(1000+tail) * time.Second),
		})
	}

	if _, err := flushUC.Handle(ctx, batch1); err != nil {
		t.Fatal(err)
	}
	if _, err := advanceUC.Handle(ctx, 50); err != nil {
		t.Fatal(err)
	}

	// 1. 维表中 DimURLPath 严格受限于 5 行，且全部为 /hot-* 热路径；溢出表记录 15 条溢出事件。
	var urlDimRows, hotDimRows int64
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE dim_value LIKE '/hot-%')
		FROM analytics_dim_uv_hourly
		WHERE website_id = $1 AND utc_hour = $2 AND dim_type = $3
	`, siteID, hourStart, rollupdomain.DimURLPath).Scan(&urlDimRows, &hotDimRows); err != nil {
		t.Fatal(err)
	}
	if urlDimRows != 5 || hotDimRows != 5 {
		t.Fatalf("expected exactly 5 hot url_path rows capped in dim table, got total=%d hot=%d", urlDimRows, hotDimRows)
	}

	var overflowEvents int64
	if err := pool.QueryRow(ctx, `
		SELECT overflow_events
		FROM analytics_dim_hourly_overflow
		WHERE website_id = $1 AND utc_hour = $2 AND dim_type = $3
	`, siteID, hourStart, rollupdomain.DimURLPath).Scan(&overflowEvents); err != nil {
		t.Fatal(err)
	}
	if overflowEvents != 15 {
		t.Fatalf("expected 15 overflow events recorded, got %d", overflowEvents)
	}

	// 2. 查询被丢弃的长尾路径 /scan-tail-12 必须自动回落 RouteHypercoreExact 且精确返回 PV=1 UV=1。
	tailRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    ownerID,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          hourStart,
		End:            hourStart.Add(time.Hour),
		Filters:        []overviewdomain.FilterClause{{Column: "url_path", Op: overviewdomain.OpEq, Value: "/scan-tail-12"}},
	})
	if err != nil {
		t.Fatalf("query dropped tail path: %v", err)
	}
	if tailRes.Stats.RouteUsed != overviewdomain.RouteHypercoreExact || tailRes.Stats.Pageviews != 1 || tailRes.Stats.Visitors != 1 {
		t.Fatalf("expected exact Hypercore fallback PV=1 UV=1 for dropped tail path, got %+v", tailRes.Stats)
	}

	// 3. 同一小时未溢出的维度（browser=chrome）继续命中高速 RouteUTCHourlySplice 并返回精确总量 30。
	browserRes, err := ovUC.Handle(ctx, overviewquery.GetOverviewInput{
		PrincipalID:    ownerID,
		WebsiteID:      siteID,
		ViewerTimezone: "UTC",
		Start:          hourStart,
		End:            hourStart.Add(time.Hour),
		Filters:        []overviewdomain.FilterClause{{Column: "browser", Op: overviewdomain.OpEq, Value: "chrome"}},
	})
	if err != nil {
		t.Fatalf("query non-overflowed browser dim: %v", err)
	}
	if browserRes.Stats.RouteUsed != overviewdomain.RouteUTCHourlySplice || browserRes.Stats.Pageviews != 30 || browserRes.Stats.Visitors != 30 {
		t.Fatalf("expected UTCHourlySplice PV=30 UV=30 for browser=chrome, got %+v", browserRes.Stats)
	}

	// 4. 第二批续增既有热路径 /hot-1 与新长尾 /scan-tail-16：热路径原位合并且总行数维持 5，溢出事件累加至 16。
	batch2 := []eventdomain.NormalizedEvent{
		{
			EventID:    idgen.MustNewV7(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  uuid.New(),
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    "/hot-1",
			Browser:    "chrome",
			CreatedAt:  hourStart.Add(30 * time.Minute),
		},
		{
			EventID:    idgen.MustNewV7(),
			WebsiteID:  siteID,
			SaltPeriod: saltPeriod,
			SessionID:  uuid.New(),
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    "/scan-tail-16",
			Browser:    "chrome",
			CreatedAt:  hourStart.Add(31 * time.Minute),
		},
	}
	if _, err := flushUC.Handle(ctx, batch2); err != nil {
		t.Fatal(err)
	}
	if _, err := advanceUC.Handle(ctx, 50); err != nil {
		t.Fatal(err)
	}
	var hot1PV int64
	if err := pool.QueryRow(ctx, `
		SELECT pageviews FROM analytics_dim_uv_hourly
		WHERE website_id = $1 AND utc_hour = $2 AND dim_type = $3 AND dim_value = '/hot-1'
	`, siteID, hourStart, rollupdomain.DimURLPath).Scan(&hot1PV); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM analytics_dim_uv_hourly
		WHERE website_id = $1 AND utc_hour = $2 AND dim_type = $3
	`, siteID, hourStart, rollupdomain.DimURLPath).Scan(&urlDimRows); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT overflow_events FROM analytics_dim_hourly_overflow
		WHERE website_id = $1 AND utc_hour = $2 AND dim_type = $3
	`, siteID, hourStart, rollupdomain.DimURLPath).Scan(&overflowEvents); err != nil {
		t.Fatal(err)
	}
	if urlDimRows != 5 || hot1PV != 4 || overflowEvents != 16 {
		t.Fatalf("expected capped 5 rows, /hot-1 pv=4, overflow=16, got rows=%d hot1PV=%d overflow=%d", urlDimRows, hot1PV, overflowEvents)
	}

	// 5. 过期维度清理同步删除 analytics_dim_hourly_overflow 对应历史记录。
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		_, pErr := rRepo.PurgeExpiredDimHourlyBatch(txCtx, hourStart.Add(2*time.Hour), 1000)
		return pErr
	}); err != nil {
		t.Fatal(err)
	}
	var remainOverflow int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM analytics_dim_hourly_overflow WHERE website_id = $1`, siteID).Scan(&remainOverflow); err != nil {
		t.Fatal(err)
	}
	if remainOverflow != 0 {
		t.Fatalf("expected expired overflow markers cleaned, got %d", remainOverflow)
	}
}

// TestP1VitalsAndTelemetryCopyFromBatchFlushPG18 实库验证泳道 1 扩展 Vitals 与泳道 3 Telemetry
// 全面采用 pgx CopyFrom 批插后落库数量与问题聚合计数准确无误。
func TestP1VitalsAndTelemetryCopyFromBatchFlushPG18(t *testing.T) {
	pool, txMgr, cleanup := openP0TestSchema(t, "p1_copy_flush")
	defer cleanup()

	ctx := context.Background()
	uRepo := userrepo.NewUserRepo()
	wRepo := websiterepo.NewWebsiteRepo()
	vRepo := vitalsrepo.NewVitalsRepo()
	tlRepo := telerepo.NewTelemetryRepo()

	_, siteID := seedP0UserAndSite(t, ctx, txMgr, uRepo, wRepo, "copy_owner", "copy.example.com", "UTC")
	now := time.Now().UTC()

	vitalsBatch := make([]vitalsdomain.VitalRecord, 0, 100)
	for i := 0; i < 100; i++ {
		rec, err := vitalsdomain.BuildVitalRecord(vitalsdomain.VitalInput{
			WebsiteID:   siteID,
			SessionID:   uuid.New(),
			URLPath:     fmt.Sprintf("/page-%d", i%5),
			MetricName:  "LCP",
			MetricValue: float64(1200 + i*10),
			Device:      "desktop",
			Browser:     "chrome",
			CreatedAt:   now.Add(-time.Duration(i) * time.Second),
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		vitalsBatch = append(vitalsBatch, rec)
	}
	vFlushed, err := vitalscmd.NewFlushVitals(txMgr, vRepo, wRepo).Handle(ctx, vitalsBatch)
	if err != nil || vFlushed != 100 {
		t.Fatalf("FlushVitals CopyFrom expected 100, got %d err=%v", vFlushed, err)
	}

	teleBatch := make([]teledomain.ErrorRecord, 0, 50)
	for i := 0; i < 50; i++ {
		rec, err := teledomain.BuildErrorRecord(teledomain.ErrorInput{
			WebsiteID:   siteID,
			SessionID:   uuid.New(),
			URLPath:     "/checkout",
			Name:        "TypeError",
			Message:     fmt.Sprintf("cannot read property #%d", i%5),
			Stack:       fmt.Sprintf("TypeError: boom\n    at fn%d (https://copy.example.com/app.js:%d:1)", i%5, 10+i%5),
			Release:     "v1.2.3",
			Environment: "production",
			Browser:     "chrome",
			OS:          "Mac OS",
			Device:      "desktop",
			OccurredAt:  now.Add(-time.Duration(i) * time.Second),
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		teleBatch = append(teleBatch, rec)
	}
	tFlushed, err := telecmd.NewFlushTelemetry(txMgr, tlRepo, wRepo).Handle(ctx, teleBatch)
	if err != nil || tFlushed != 50 {
		t.Fatalf("FlushTelemetry CopyFrom expected 50, got %d err=%v", tFlushed, err)
	}

	var vitalsRows, errorRows, issueRows, totalOccurrences int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_web_vitals WHERE website_id = $1`, siteID).Scan(&vitalsRows); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ingest_error_events WHERE website_id = $1`, siteID).Scan(&errorRows); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(occurrences), 0) FROM ingest_error_issues WHERE website_id = $1`, siteID).Scan(&issueRows, &totalOccurrences); err != nil {
		t.Fatal(err)
	}
	if vitalsRows != 100 || errorRows != 50 || issueRows != 5 || totalOccurrences != 50 {
		t.Fatalf("unexpected copy batch counts: vitals=%d errors=%d issues=%d occ=%d", vitalsRows, errorRows, issueRows, totalOccurrences)
	}
}
