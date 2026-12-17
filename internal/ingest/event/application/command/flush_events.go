package command

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	eventdomain "umami-go/internal/ingest/event/domain"
	"umami-go/shared/infrastructure/database"
)

// FlushEvents 为泳道 1 后台批刷写用例：
// 整批事件在单条 database.RunTx 内原子完成站点生命周期过滤、session_seq 解析、xid8 水位登记、
// 幂等合入核心事件表与按真实净新增修正水位（规范 §4.3）。
type FlushEvents struct {
	txMgr      database.TransactionManager
	repo       eventdomain.EventRepository
	lifecycles eventdomain.WebsiteLifecycleReader
}

func NewFlushEvents(txMgr database.TransactionManager, repo eventdomain.EventRepository) *FlushEvents {
	return &FlushEvents{txMgr: txMgr, repo: repo}
}

// WithWebsiteLifecycleReader 挂载站点生命周期窄口，在批刷事务内剔除已软删除站点及早于 reset_at 的残留事件。
func (uc *FlushEvents) WithWebsiteLifecycleReader(r eventdomain.WebsiteLifecycleReader) *FlushEvents {
	uc.lifecycles = r
	return uc
}

func (uc *FlushEvents) Handle(ctx context.Context, events []eventdomain.NormalizedEvent) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()

	type siteBounds struct {
		count int32
		minAt time.Time
		maxAt time.Time
	}

	var copied int64
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		activeEvents := events
		if uc.lifecycles != nil {
			siteIDSet := make(map[uuid.UUID]struct{}, len(events))
			siteIDs := make([]uuid.UUID, 0, len(events))
			for _, ev := range events {
				if _, ok := siteIDSet[ev.WebsiteID]; !ok {
					siteIDSet[ev.WebsiteID] = struct{}{}
					siteIDs = append(siteIDs, ev.WebsiteID)
				}
			}
			states, err := uc.lifecycles.ListLifecyclesByIDs(txCtx, siteIDs)
			if err != nil {
				return fmt.Errorf("load website lifecycles: %w", err)
			}
			filtered := make([]eventdomain.NormalizedEvent, 0, len(events))
			for _, ev := range events {
				st, ok := states[ev.WebsiteID]
				if !ok || !st.Active {
					continue
				}
				if st.ResetAt != nil && ev.CreatedAt.UTC().Before(st.ResetAt.UTC()) {
					continue
				}
				filtered = append(filtered, ev)
			}
			activeEvents = filtered
		}
		if len(activeEvents) == 0 {
			return nil
		}

		keys := make([]eventdomain.SessionSeqKey, len(activeEvents))
		for i, ev := range activeEvents {
			keys[i] = eventdomain.SessionSeqKey{
				SaltPeriod: ev.SaltPeriod.UTC(),
				WebsiteID:  ev.WebsiteID,
				SessionID:  ev.SessionID,
			}
		}

		seqMap, err := uc.repo.ResolveSessionSeqs(txCtx, keys, now)
		if err != nil {
			return fmt.Errorf("resolve session_seq: %w", err)
		}

		enriched := make([]eventdomain.NormalizedEvent, len(activeEvents))
		bounds := make(map[uuid.UUID]*siteBounds)
		for i, ev := range activeEvents {
			k := eventdomain.SessionSeqKey{
				SaltPeriod: ev.SaltPeriod.UTC(),
				WebsiteID:  ev.WebsiteID,
				SessionID:  ev.SessionID,
			}
			seq, ok := seqMap[k]
			if !ok {
				return fmt.Errorf("missing resolved session_seq for session %s", ev.SessionID)
			}
			ev.SessionSeq = seq
			enriched[i] = ev

			b, exists := bounds[ev.WebsiteID]
			if !exists {
				bounds[ev.WebsiteID] = &siteBounds{
					count: 1,
					minAt: ev.CreatedAt,
					maxAt: ev.CreatedAt,
				}
			} else {
				b.count++
				if ev.CreatedAt.Before(b.minAt) {
					b.minAt = ev.CreatedAt
				}
				if ev.CreatedAt.After(b.maxAt) {
					b.maxAt = ev.CreatedAt
				}
			}
		}

		// 先按站登记占位 xid8 水位取得 batch_id，再幂等合入事件表，并按真实净新增结果修正或清理空水位。
		batchIDs := make(map[uuid.UUID]int64, len(bounds))
		for siteID, b := range bounds {
			batchID, err := uc.repo.RecordBatchWatermark(txCtx, siteID, b.count, b.minAt, b.maxAt)
			if err != nil {
				return fmt.Errorf("record watermark for site %s: %w", siteID, err)
			}
			batchIDs[siteID] = batchID
		}

		n, siteStats, err := uc.repo.CopyEvents(txCtx, enriched, batchIDs)
		if err != nil {
			return fmt.Errorf("copy events: %w", err)
		}

		for siteID, batchID := range batchIDs {
			orig := bounds[siteID]
			st, ok := siteStats[siteID]
			if !ok || st.InsertedCount == 0 {
				if err := uc.repo.DeleteBatchWatermarkByID(txCtx, batchID); err != nil {
					return fmt.Errorf("delete empty watermark for site %s: %w", siteID, err)
				}
				continue
			}
			if st.InsertedCount != orig.count || !st.MinCreatedAt.Equal(orig.minAt) || !st.MaxCreatedAt.Equal(orig.maxAt) {
				if err := uc.repo.UpdateBatchWatermarkStats(txCtx, batchID, st.InsertedCount, st.MinCreatedAt, st.MaxCreatedAt); err != nil {
					return fmt.Errorf("update net watermark for site %s: %w", siteID, err)
				}
			}
		}

		copied = n
		return nil
	}); err != nil {
		return 0, err
	}
	return copied, nil
}
