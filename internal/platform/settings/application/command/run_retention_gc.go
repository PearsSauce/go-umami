package command

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/infrastructure/database"
)

const (
	retentionEventBatchSize   int32 = 5000
	retentionRollupBatchSize  int32 = 10000
	retentionAuxBatchSize     int32 = 5000
	retentionMaxBatchesPerRun       = 20
	retentionBackfillLimit    int32 = 500
	retentionAdvisoryLockKey        = "umami.platform.retention_gc"
	minAuthAuditRetentionDays       = 30
	stepUpTicketRetentionDays       = 7
)

// RetentionGCService 承载四层冷热数据保留策略的 Dry-Run 预览与分批短事务清理编排（规范 §2.4 & §4.3）。
// 业务编排收归 platform.settings 应用层，避免组合根 adapters.go 越权承载业务流程与事务控制。
type RetentionGCService struct {
	consecutiveFailures atomic.Uint64
	txMgr               database.TransactionManager
	locker              database.AdvisoryLocker
	events              settingsdomain.EventRetentionPort
	tele                settingsdomain.TelemetryRetentionPort
	vitals              settingsdomain.VitalsRetentionPort
	rollups             settingsdomain.RollupRetentionPort
	authn               settingsdomain.AuthnRetentionPort
	linkHits            settingsdomain.LinkHitRetentionPort
	security            settingsdomain.SecurityRetentionPort
	backfillLimit       int32
}

func NewRetentionGCService(
	txMgr database.TransactionManager,
	events settingsdomain.EventRetentionPort,
	tele settingsdomain.TelemetryRetentionPort,
	vitals settingsdomain.VitalsRetentionPort,
	rollups settingsdomain.RollupRetentionPort,
) *RetentionGCService {
	svc := &RetentionGCService{
		txMgr:         txMgr,
		events:        events,
		tele:          tele,
		vitals:        vitals,
		rollups:       rollups,
		backfillLimit: retentionBackfillLimit,
	}
	if locker, ok := txMgr.(database.AdvisoryLocker); ok {
		svc.locker = locker
	}
	return svc
}

// WithLocker 显式绑定跨副本分布式 advisory lock，防止多副本或手动触发并发执行保留期 GC。
func (s *RetentionGCService) WithLocker(locker database.AdvisoryLocker) *RetentionGCService {
	s.locker = locker
	return s
}

// WithAuxiliaryPurgers 挂载过期认证会话/审计与短链/像素明细留痕清理窄口，防止冷表长期只增不删。
func (s *RetentionGCService) WithAuxiliaryPurgers(
	authn settingsdomain.AuthnRetentionPort,
	linkHits settingsdomain.LinkHitRetentionPort,
) *RetentionGCService {
	s.authn = authn
	s.linkHits = linkHits
	return s
}

// WithSecurityPurger 挂载过期 Step-Up 二次确认票据清理窄口，闭合全仓全部冷表生命周期治理。
func (s *RetentionGCService) WithSecurityPurger(security settingsdomain.SecurityRetentionPort) *RetentionGCService {
	s.security = security
	return s
}

// WithBackfillLimit 允许测试覆盖单轮回填上限，以验证回填未完成时的删除水位闸门。
func (s *RetentionGCService) WithBackfillLimit(limit int32) *RetentionGCService {
	if limit > 0 {
		s.backfillLimit = limit
	}
	return s
}

func (s *RetentionGCService) resolveEffectiveCutoffs(
	ctx context.Context,
	policy settingsdomain.RetentionPolicy,
) (detailCutoff, dimCutoff time.Time, hourlyCutoff, summaryDay *time.Time, watermarkCapped, pendingDaily bool, err error) {
	detailCutoff = policy.DetailCutoff.UTC()
	dimCutoff = policy.DimCutoff.UTC()
	if policy.HourlyCutoff != nil {
		h := policy.HourlyCutoff.UTC()
		hourlyCutoff = &h
	}
	if policy.SummaryLocalDayCutoff != nil {
		d := policy.SummaryLocalDayCutoff.UTC()
		summaryDay = &d
	}

	var minUnprocessed, oldestPending *time.Time
	if err = database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		var qErr error
		minUnprocessed, qErr = s.events.GetMinUnprocessedWatermarkCreatedAt(txCtx)
		if qErr != nil {
			return qErr
		}
		oldestPending, qErr = s.rollups.FirstPendingDailyEvent(txCtx)
		return qErr
	}); err != nil {
		return detailCutoff, dimCutoff, hourlyCutoff, summaryDay, false, false, err
	}

	// 汇总水位护栏：禁止清理尚未汇总进日/小时位图的原始事件，防止漏计总 PV/UV。
	applyGuard := func(guard time.Time) (capped bool) {
		if guard.Before(detailCutoff) {
			detailCutoff = guard
			capped = true
		}
		if guard.Before(dimCutoff) {
			dimCutoff = guard
			capped = true
		}
		if hourlyCutoff != nil && guard.Before(*hourlyCutoff) {
			g := guard
			hourlyCutoff = &g
			capped = true
		}
		if summaryDay != nil {
			safeGuardDay := time.Date(guard.Year(), guard.Month(), guard.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
			if safeGuardDay.Before(*summaryDay) {
				summaryDay = &safeGuardDay
				capped = true
			}
		}
		return capped
	}
	// 分开上报采集批次积压与存量回填，避免把回填保护误报为未处理的采集批次。
	if minUnprocessed != nil {
		watermarkCapped = applyGuard(minUnprocessed.UTC())
	}
	if oldestPending != nil {
		pendingDaily = true
		applyGuard(oldestPending.UTC().Truncate(time.Hour))
	}
	return detailCutoff, dimCutoff, hourlyCutoff, summaryDay, watermarkCapped, pendingDaily, nil
}

func (s *RetentionGCService) PreviewRetentionPurge(ctx context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCPreview, error) {
	detailCutoff, dimCutoff, hourlyCutoff, summaryDay, capped, pendingDaily, err := s.resolveEffectiveCutoffs(ctx, policy)
	if err != nil {
		return settingsdomain.RetentionGCPreview{}, err
	}
	dimCutoffHour := dimCutoff.UTC().Truncate(time.Hour)
	var hourlyCutoffHour *time.Time
	if hourlyCutoff != nil {
		h := hourlyCutoff.UTC().Truncate(time.Hour)
		hourlyCutoffHour = &h
	}

	backfillMaxDay := time.Date(detailCutoff.Year(), detailCutoff.Month(), detailCutoff.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	backfillCapped := pendingDaily
	var earliestPending *time.Time
	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		var qErr error
		earliestPending, qErr = s.rollups.GetEarliestPendingBackfillDay(txCtx, backfillMaxDay)
		return qErr
	}); err != nil {
		return settingsdomain.RetentionGCPreview{}, err
	}
	if earliestPending != nil {
		safeDetailCutoff := earliestPending.UTC().AddDate(0, 0, -1)
		if safeDetailCutoff.Before(detailCutoff) {
			detailCutoff = safeDetailCutoff
			backfillCapped = true
		}
	}

	out := settingsdomain.RetentionGCPreview{
		DetailRetentionDays:     policy.DetailRetentionDays,
		DimRetentionDays:        policy.DimRetentionDays,
		HourlyRetentionDays:     policy.HourlyRetentionDays,
		SummaryRetentionDays:    policy.SummaryRetentionDays,
		DetailCutoff:            policy.DetailCutoff.UTC(),
		EffectiveDetailCutoff:   detailCutoff,
		DimCutoff:               dimCutoffHour,
		HourlyCutoff:            hourlyCutoffHour,
		SummaryLocalDayCutoff:   summaryDay,
		UnprocessedWatermarkCap: capped,
		BackfillWatermarkCap:    backfillCapped,
	}

	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		evCnt, seqCnt, qErr := s.events.PreviewExpiredEvents(txCtx, detailCutoff, policy.SessionSaltCutoff)
		if qErr != nil {
			return qErr
		}
		out.EventsToDelete = evCnt
		out.SessionSeqToDelete = seqCnt
		return nil
	}); err != nil {
		return out, err
	}

	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		rc, qErr := s.rollups.PreviewRollupRetention(txCtx, dimCutoffHour, detailCutoff, hourlyCutoffHour, summaryDay)
		if qErr != nil {
			return qErr
		}
		out.DimRowsToDelete = rc.DimRowsToDelete
		out.VisitRowsToDelete = rc.VisitRowsToDelete
		out.HourlyRowsToDelete = rc.HourlyRowsToDelete
		out.DailyRowsToFold = rc.DailyRowsToFold
		out.DailyRowsPreserved = rc.DailyRowsPreserved
		out.ArchiveSitesCount = rc.ArchiveSitesCount
		return nil
	}); err != nil {
		return out, err
	}

	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		tCnt, qErr := s.tele.CountExpiredTelemetry(txCtx, detailCutoff)
		if qErr != nil {
			return qErr
		}
		out.TelemetryToDelete = tCnt
		vCnt, qErr := s.vitals.CountExpiredVitals(txCtx, detailCutoff)
		if qErr != nil {
			return qErr
		}
		out.VitalsToDelete = vCnt
		return nil
	}); err != nil {
		return out, err
	}

	sessionCutoff, auditCutoff, _ := deriveAuxiliaryCutoffs(policy.Now, detailCutoff)
	if s.authn != nil {
		if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
			sCnt, aCnt, qErr := s.authn.CountExpiredAuthRecords(txCtx, sessionCutoff, auditCutoff)
			if qErr != nil {
				return qErr
			}
			out.AuthSessionsToDelete = sCnt
			out.AuthAuditsToDelete = aCnt
			return nil
		}); err != nil {
			return out, err
		}
	}
	if s.linkHits != nil {
		if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
			lCnt, qErr := s.linkHits.CountExpiredLinkHits(txCtx, detailCutoff)
			if qErr != nil {
				return qErr
			}
			out.LinkHitsToDelete = lCnt
			return nil
		}); err != nil {
			return out, err
		}
	}
	if s.security != nil {
		stepUpCutoff := deriveStepUpCutoff(policy.Now)
		if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
			tCnt, qErr := s.security.CountExpiredStepUpTickets(txCtx, stepUpCutoff)
			if qErr != nil {
				return qErr
			}
			out.StepUpTicketsToDelete = tCnt
			return nil
		}); err != nil {
			return out, err
		}
	}

	return out, nil
}

func (s *RetentionGCService) ConsecutiveFailures() uint64 { return s.consecutiveFailures.Load() }

func (s *RetentionGCService) RunRetentionPurge(ctx context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCReport, error) {
	report, err := s.runRetentionPurge(ctx, policy)
	if err != nil {
		s.consecutiveFailures.Add(1)
	} else if !report.LockSkipped {
		s.consecutiveFailures.Store(0)
	}
	return report, err
}

func (s *RetentionGCService) runRetentionPurge(ctx context.Context, policy settingsdomain.RetentionPolicy) (settingsdomain.RetentionGCReport, error) {
	if s.locker != nil {
		release, acquired, lockErr := s.locker.TryAcquire(ctx, retentionAdvisoryLockKey)
		if lockErr != nil {
			return settingsdomain.RetentionGCReport{Cutoff: policy.DetailCutoff.UTC()}, lockErr
		}
		if !acquired {
			return settingsdomain.RetentionGCReport{
				Cutoff:      policy.DetailCutoff.UTC(),
				LockSkipped: true,
			}, nil
		}
		defer release()
	}

	// 每笔事务只处理一个站点的一个自然日，释放汇总锁后再取下一日。
	var rebuilt int64
	for step := int32(0); step < s.backfillLimit; step++ {
		var progress, written bool
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			var stepErr error
			progress, written, stepErr = s.rollups.BackfillDailyStep(txCtx, policy.Now)
			return stepErr
		}); err != nil {
			return settingsdomain.RetentionGCReport{Cutoff: policy.DetailCutoff, BackfilledDailyRows: rebuilt}, err
		}
		if !progress {
			break
		}
		if written {
			rebuilt++
		}
	}

	detailCutoff, dimCutoff, hourlyCutoff, summaryDay, capped, pendingDaily, err := s.resolveEffectiveCutoffs(ctx, policy)
	if err != nil {
		return settingsdomain.RetentionGCReport{Cutoff: policy.DetailCutoff.UTC()}, err
	}
	dimCutoffHour := dimCutoff.UTC().Truncate(time.Hour)
	var hourlyCutoffHour *time.Time
	if hourlyCutoff != nil {
		h := hourlyCutoff.UTC().Truncate(time.Hour)
		hourlyCutoffHour = &h
	}
	rep := settingsdomain.RetentionGCReport{
		Cutoff:                  policy.DetailCutoff.UTC(),
		EffectiveDetailCutoff:   detailCutoff,
		UnprocessedWatermarkCap: capped,
		BackfillWatermarkCap:    pendingDaily,
		HasMore:                 pendingDaily,
		BackfilledDailyRows:     rebuilt,
	}

	// 1. 清理明细前先对缺失访次统计的存量历史日行做无损回填；
	//    若仍有未完成回填的自然日，强制以「最早待回填日 - 1 天」收敛明细删除水位，严禁误删待回填源事件。
	backfillLimit := s.backfillLimit
	if backfillLimit <= 0 {
		backfillLimit = retentionBackfillLimit
	}
	backfillMaxDay := time.Date(detailCutoff.Year(), detailCutoff.Month(), detailCutoff.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	var missingRows []settingsdomain.RetentionMissingDailyRow
	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		var qErr error
		missingRows, qErr = s.rollups.ListDailyRowsMissingVisitStats(txCtx, backfillMaxDay, backfillLimit)
		return qErr
	}); err != nil {
		return rep, err
	}
	for _, row := range missingRows {
		loc, locErr := time.LoadLocation(row.ReportTimezone)
		if locErr != nil {
			loc = time.UTC
		}
		dayStart := time.Date(row.LocalDay.Year(), row.LocalDay.Month(), row.LocalDay.Day(), 0, 0, 0, 0, loc).UTC()
		dayEnd := time.Date(row.LocalDay.Year(), row.LocalDay.Month(), row.LocalDay.Day()+1, 0, 0, 0, 0, loc).UTC()
		var visits, bounces, durSec int64
		if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
			var cErr error
			visits, bounces, durSec, cErr = s.events.ComputeDailyVisitStatsForWindow(txCtx, row.WebsiteID, dayStart, dayEnd)
			return cErr
		}); err != nil {
			return rep, err
		}
		if visits <= 0 {
			if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
				_, mErr := s.rollups.MarkDailyVisitStatsBackfilled(txCtx, row.WebsiteID, row.LocalDay, policy.Now)
				return mErr
			}); err != nil {
				return rep, err
			}
			continue
		}
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			updated, uErr := s.rollups.ApplyDailyVisitStatsBackfill(txCtx, row.WebsiteID, row.LocalDay, visits, bounces, durSec, policy.Now)
			if uErr != nil {
				return uErr
			}
			rep.BackfilledDailyRows += updated
			return nil
		}); err != nil {
			return rep, err
		}
	}

	var earliestPending *time.Time
	if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
		var qErr error
		earliestPending, qErr = s.rollups.GetEarliestPendingBackfillDay(txCtx, backfillMaxDay)
		return qErr
	}); err != nil {
		return rep, err
	}
	if earliestPending != nil {
		safeDetailCutoff := earliestPending.UTC().AddDate(0, 0, -1)
		if safeDetailCutoff.Before(detailCutoff) {
			detailCutoff = safeDetailCutoff
			rep.EffectiveDetailCutoff = detailCutoff
			rep.BackfillWatermarkCap = true
			rep.HasMore = true
		}
	}

	// 2. 分批独立短事务清理超期原始事件，规避单事务删除数十万行导致的锁表与 WAL 突刺。
	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			var dErr error
			n, dErr = s.events.PurgeExpiredWebsiteEventsBatch(txCtx, detailCutoff, retentionEventBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.EventsDeleted += n
		if n < int64(retentionEventBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	// 3. 清理已汇总的旧批次水位与超期月盐会话映射（严禁触碰 ingest_site_seq_counter）。
	if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
		wmDel, seqDel, dErr := s.events.PurgeExpiredWatermarksAndSessionSeq(txCtx, detailCutoff, policy.SessionSaltCutoff)
		if dErr != nil {
			return dErr
		}
		rep.WatermarksDeleted = wmDel
		rep.SessionSeqDeleted = seqDel
		return nil
	}); err != nil {
		return rep, err
	}

	// 4. 先推进维表完整覆盖水位至整点小时，再按整点边界分批清理维度小时位图，杜绝半删小时桶被误路由。
	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			if batch == 0 {
				if aErr := s.rollups.AdvanceDimCompleteSince(txCtx, dimCutoffHour, policy.Now); aErr != nil {
					return aErr
				}
			}
			var dErr error
			n, dErr = s.rollups.PurgeExpiredDimHourlyBatch(txCtx, dimCutoffHour, retentionRollupBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.DimRowsDeleted += n
		if n < int64(retentionRollupBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
		var n int64
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			var dErr error
			n, dErr = s.rollups.PurgeExpiredVisitSummaryBatch(txCtx, detailCutoff, retentionRollupBatchSize)
			return dErr
		}); err != nil {
			return rep, err
		}
		rep.VisitRowsDeleted += n
		if n < int64(retentionRollupBatchSize) {
			break
		}
		if batch == retentionMaxBatchesPerRun-1 {
			rep.HasMore = true
		}
	}

	// 5. 先推进全站小时表完整覆盖水位至整点，再按需清理超期 UTC 小时位图。
	if hourlyCutoffHour != nil {
		if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
			if aErr := s.rollups.AdvanceHourlyCompleteSince(txCtx, *hourlyCutoffHour, policy.Now); aErr != nil {
				return aErr
			}
			n, dErr := s.rollups.PurgeExpiredUTCHourly(txCtx, *hourlyCutoffHour)
			if dErr != nil {
				return dErr
			}
			rep.HourlyRowsDeleted = n
			return nil
		}); err != nil {
			return rep, err
		}
	}

	// 6. 按站点独立短事务先原子折叠进永久总计基线再删日行，确保总 PV/精确总 UV 永不丢失。
	if summaryDay != nil {
		var siteIDs []uuid.UUID
		if err := database.RunReadTx(ctx, s.txMgr, func(txCtx context.Context) error {
			var lErr error
			siteIDs, lErr = s.rollups.ListWebsitesWithExpiredSiteTZDaily(txCtx, *summaryDay)
			return lErr
		}); err != nil {
			return rep, err
		}
		for _, siteID := range siteIDs {
			if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
				folded, fErr := s.rollups.FoldExpiredSiteTZDailyForSite(txCtx, siteID, *summaryDay, policy.Now)
				if fErr != nil {
					return fErr
				}
				rep.DailyRowsFolded += folded
				return nil
			}); err != nil {
				return rep, err
			}
		}
	}
	rep.RollupsDeleted = rep.DimRowsDeleted + rep.VisitRowsDeleted + rep.HourlyRowsDeleted + rep.DailyRowsFolded

	// 7. 清理超期错误监控样本与 Core Web Vitals。
	if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
		n, dErr := s.tele.PurgeExpiredTelemetry(txCtx, detailCutoff)
		rep.TelemetryRows = n
		return dErr
	}); err != nil {
		return rep, err
	}

	if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
		n, dErr := s.vitals.PurgeExpiredVitals(txCtx, detailCutoff)
		rep.VitalsRows = n
		return dErr
	}); err != nil {
		return rep, err
	}

	// 8. 分批清理过期/已撤销会话、历史认证审计（至少保底 30 天安全溯源期）与过期 OIDC 临时表记录。
	sessionCutoff, auditCutoff, oidcCutoff := deriveAuxiliaryCutoffs(policy.Now, detailCutoff)
	if s.authn != nil {
		for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
			var sessDel, auditDel int64
			if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
				var dErr error
				sessDel, auditDel, dErr = s.authn.PurgeExpiredAuthRecords(txCtx, sessionCutoff, auditCutoff, oidcCutoff, retentionAuxBatchSize)
				return dErr
			}); err != nil {
				return rep, err
			}
			rep.AuthSessionsDeleted += sessDel
			rep.AuthAuditsDeleted += auditDel
			if sessDel < int64(retentionAuxBatchSize) && auditDel < int64(retentionAuxBatchSize) {
				break
			}
			if batch == retentionMaxBatchesPerRun-1 {
				rep.HasMore = true
			}
		}
	}

	// 9. 分批清理超期短链/像素明细留痕（保留 workspace_links.hit_count 累计总计数）。
	if s.linkHits != nil {
		for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
			var n int64
			if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
				var dErr error
				n, dErr = s.linkHits.PurgeExpiredLinkHitsBatch(txCtx, detailCutoff, retentionAuxBatchSize)
				return dErr
			}); err != nil {
				return rep, err
			}
			rep.LinkHitsDeleted += n
			if n < int64(retentionAuxBatchSize) {
				break
			}
			if batch == retentionMaxBatchesPerRun-1 {
				rep.HasMore = true
			}
		}
	}

	// 10. 分批清理超期或已消费超期的 Step-Up 二次确认票据（保底保留 7 天以供安全审计）。
	if s.security != nil {
		stepUpCutoff := deriveStepUpCutoff(policy.Now)
		for batch := 0; batch < retentionMaxBatchesPerRun; batch++ {
			var n int64
			if err := database.RunTx(ctx, s.txMgr, func(txCtx context.Context) error {
				var dErr error
				n, dErr = s.security.PurgeExpiredStepUpTicketsBatch(txCtx, stepUpCutoff, retentionAuxBatchSize)
				return dErr
			}); err != nil {
				return rep, err
			}
			rep.StepUpTicketsDeleted += n
			if n < int64(retentionAuxBatchSize) {
				break
			}
			if batch == retentionMaxBatchesPerRun-1 {
				rep.HasMore = true
			}
		}
	}

	return rep, nil
}

func deriveStepUpCutoff(now time.Time) time.Time {
	nowUTC := now.UTC()
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}
	return nowUTC.AddDate(0, 0, -stepUpTicketRetentionDays)
}

func deriveAuxiliaryCutoffs(now, detailCutoff time.Time) (sessionCutoff, auditCutoff, oidcCutoff time.Time) {
	nowUTC := now.UTC()
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}
	minAuditFloor := nowUTC.AddDate(0, 0, -minAuthAuditRetentionDays)
	sessionCutoff = minAuditFloor
	auditCutoff = detailCutoff.UTC()
	if auditCutoff.After(minAuditFloor) {
		auditCutoff = minAuditFloor
	}
	oidcCutoff = nowUTC.AddDate(0, 0, -1)
	return sessionCutoff, auditCutoff, oidcCutoff
}
