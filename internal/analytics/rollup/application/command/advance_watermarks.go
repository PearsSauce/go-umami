package command

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	rollupdomain "umami-go/internal/analytics/rollup/domain"
	"umami-go/shared/infrastructure/database"
)

// AdvanceResult 描述单次 xid8 安全水位推进的处理结果。
type AdvanceResult struct {
	LockAcquired     bool
	BatchesProcessed int
	EventsAggregated int
}

// AdvanceWatermarks 为 analytics.rollup 核心写用例：
// 在单条受 lock_timeout=2s 与事务级 advisory lock 保护的 RunTx 内，
// 按 commit_xid < pg_snapshot_xmin 认领已提交安全批次，合并四张位图/摘要表并原子标记 processed=TRUE。
type AdvanceWatermarks struct {
	txMgr      database.TransactionManager
	batches    rollupdomain.IngestBatchSource
	siteTZs    rollupdomain.WebsiteTimezoneReader
	rollupRepo rollupdomain.Repository
}

func NewAdvanceWatermarks(
	txMgr database.TransactionManager,
	batches rollupdomain.IngestBatchSource,
	siteTZs rollupdomain.WebsiteTimezoneReader,
	rollupRepo rollupdomain.Repository,
) *AdvanceWatermarks {
	return &AdvanceWatermarks{
		txMgr:      txMgr,
		batches:    batches,
		siteTZs:    siteTZs,
		rollupRepo: rollupRepo,
	}
}

func (uc *AdvanceWatermarks) Handle(ctx context.Context, maxBatches int32) (AdvanceResult, error) {
	if maxBatches <= 0 {
		maxBatches = 50
	}
	now := time.Now().UTC()
	var res AdvanceResult

	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		locked, err := uc.rollupRepo.PrepareRollupTx(txCtx)
		if err != nil {
			return err
		}
		if !locked {
			return nil
		}
		res.LockAcquired = true

		claimed, err := uc.batches.ClaimSafeWatermarks(txCtx, maxBatches)
		if err != nil {
			return fmt.Errorf("claim safe watermarks: %w", err)
		}
		if len(claimed) == 0 {
			return nil
		}

		bySite := make(map[uuid.UUID][]int64)
		allBatchIDs := make([]int64, 0, len(claimed))
		for _, wm := range claimed {
			bySite[wm.WebsiteID] = append(bySite[wm.WebsiteID], wm.BatchID)
			allBatchIDs = append(allBatchIDs, wm.BatchID)
		}

		for siteID, batchIDs := range bySite {
			meta, err := uc.siteTZs.GetWebsiteRollupMeta(txCtx, siteID)
			if err != nil {
				return fmt.Errorf("load site rollup meta %s: %w", siteID, err)
			}
			// 站点已软删除或不存在时跳过汇总但仍标记其批次已消费，防止单站删除拖垮同轮其他正常站点的位图推进。
			if !meta.Active {
				slog.Warn("skip rollup for inactive website", "website_id", siteID, "batches", len(batchIDs))
				continue
			}
			events, err := uc.batches.ListEventsByBatchIDs(txCtx, siteID, batchIDs)
			if err != nil {
				return fmt.Errorf("load events for site %s: %w", siteID, err)
			}
			if meta.ResetAt != nil {
				cutoff := meta.ResetAt.UTC()
				filtered := events[:0]
				for _, ev := range events {
					if !ev.CreatedAt.UTC().Before(cutoff) {
						filtered = append(filtered, ev)
					}
				}
				events = filtered
			}
			if len(events) == 0 {
				continue
			}

			agg, err := rollupdomain.AggregateEvents(meta.ReportTimezone, events)
			if err != nil {
				return fmt.Errorf("aggregate events for site %s: %w", siteID, err)
			}
			// 先落盘访次摘要并计算跨批次精确差分，再合并进主时区日汇总表，保证 6 项核心指标严格对齐。
			visitDeltasByDay, err := uc.rollupRepo.UpsertVisitSummaries(txCtx, siteID, agg.Visits)
			if err != nil {
				return err
			}
			for i := range agg.SiteTZDaily {
				dayKey := agg.SiteTZDaily[i].LocalDay.Format("2006-01-02")
				if vd, ok := visitDeltasByDay[dayKey]; ok {
					agg.SiteTZDaily[i].Visits += vd.Visits
					agg.SiteTZDaily[i].Bounces += vd.Bounces
					agg.SiteTZDaily[i].TotalDurationSec += vd.TotalDurationSec
				}
			}
			if err := uc.rollupRepo.MergeSiteTZDaily(txCtx, siteID, agg.SiteTZDaily, now); err != nil {
				return err
			}
			if err := uc.rollupRepo.MergeUTCHourly(txCtx, siteID, agg.UTCHourly, now); err != nil {
				return err
			}
			if err := uc.rollupRepo.MergeDimHourly(txCtx, siteID, agg.DimHourly); err != nil {
				return err
			}
			res.EventsAggregated += len(events)
		}

		if err := uc.batches.MarkWatermarksProcessed(txCtx, allBatchIDs); err != nil {
			return fmt.Errorf("mark watermarks processed: %w", err)
		}
		res.BatchesProcessed = len(allBatchIDs)
		return nil
	})
	if err != nil {
		return AdvanceResult{}, err
	}
	return res, nil
}
