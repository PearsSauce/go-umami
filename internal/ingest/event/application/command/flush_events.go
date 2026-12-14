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
// 整批事件在单条 database.RunTx 内原子完成 session_seq 解析、CopyFrom 落库与 xid8 水位登记（规范 §4.3）。
type FlushEvents struct {
	txMgr database.TransactionManager
	repo  eventdomain.EventRepository
}

func NewFlushEvents(txMgr database.TransactionManager, repo eventdomain.EventRepository) *FlushEvents {
	return &FlushEvents{txMgr: txMgr, repo: repo}
}

func (uc *FlushEvents) Handle(ctx context.Context, events []eventdomain.NormalizedEvent) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	keys := make([]eventdomain.SessionSeqKey, len(events))
	for i, ev := range events {
		keys[i] = eventdomain.SessionSeqKey{
			SaltPeriod: ev.SaltPeriod.UTC(),
			WebsiteID:  ev.WebsiteID,
			SessionID:  ev.SessionID,
		}
	}

	type siteBounds struct {
		count int32
		minAt time.Time
		maxAt time.Time
	}

	var copied int64
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		seqMap, err := uc.repo.ResolveSessionSeqs(txCtx, keys, now)
		if err != nil {
			return fmt.Errorf("resolve session_seq: %w", err)
		}

		enriched := make([]eventdomain.NormalizedEvent, len(events))
		bounds := make(map[uuid.UUID]*siteBounds)
		for i, ev := range events {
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

		n, err := uc.repo.CopyEvents(txCtx, enriched)
		if err != nil {
			return fmt.Errorf("copy events: %w", err)
		}
		copied = n

		for siteID, b := range bounds {
			if err := uc.repo.RecordBatchWatermark(txCtx, siteID, b.count, b.minAt, b.maxAt); err != nil {
				return fmt.Errorf("record watermark for site %s: %w", siteID, err)
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return copied, nil
}
