package worker

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	"umami-go/shared/infrastructure/database"
)

type stubTx struct{ database.Transaction }

func (s *stubTx) Commit(context.Context) error   { return nil }
func (s *stubTx) Rollback(context.Context) error { return nil }

type stubTxMgr struct{}

func (m *stubTxMgr) Begin(context.Context) (database.Transaction, error)         { return &stubTx{}, nil }
func (m *stubTxMgr) BeginReadOnly(context.Context) (database.Transaction, error) { return &stubTx{}, nil }

type stubEventRepo struct {
	copied atomic.Int64
}

func (r *stubEventRepo) ResolveSessionSeqs(_ context.Context, keys []eventdomain.SessionSeqKey, _ time.Time) (map[eventdomain.SessionSeqKey]int32, error) {
	out := make(map[eventdomain.SessionSeqKey]int32, len(keys))
	for i, k := range keys {
		out[k] = int32(i + 1)
	}
	return out, nil
}

func (r *stubEventRepo) RecordBatchWatermark(context.Context, uuid.UUID, int32, time.Time, time.Time) (int64, error) {
	return 1, nil
}

func (r *stubEventRepo) UpdateBatchWatermarkStats(context.Context, int64, int32, time.Time, time.Time) error {
	return nil
}

func (r *stubEventRepo) DeleteBatchWatermarkByID(context.Context, int64) error {
	return nil
}

func (r *stubEventRepo) CopyEvents(_ context.Context, events []eventdomain.NormalizedEvent, _ map[uuid.UUID]int64) (int64, map[uuid.UUID]eventdomain.SiteBatchInsertStats, error) {
	// 模拟短耗时落盘，验证 Stop(ctx) 会同步等待排空完成而非提前返回。
	time.Sleep(15 * time.Millisecond)
	r.copied.Add(int64(len(events)))
	stats := make(map[uuid.UUID]eventdomain.SiteBatchInsertStats)
	for _, ev := range events {
		st := stats[ev.WebsiteID]
		if st.InsertedCount == 0 {
			st = eventdomain.SiteBatchInsertStats{InsertedCount: 1, MinCreatedAt: ev.CreatedAt, MaxCreatedAt: ev.CreatedAt}
		} else {
			st.InsertedCount++
		}
		stats[ev.WebsiteID] = st
	}
	return int64(len(events)), stats, nil
}

func TestFlusherStopDrainsAllPendingBeforeReturn(t *testing.T) {
	w, err := eventwal.Open(filepath.Join(t.TempDir(), "drain.wal"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	siteID := uuid.New()
	now := time.Now().UTC()
	for i := 0; i < 7; i++ {
		if err := w.Append(eventdomain.NormalizedEvent{
			EventID:    uuid.New(),
			WebsiteID:  siteID,
			SaltPeriod: eventdomain.MonthSaltPeriod(now),
			SessionID:  uuid.New(),
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    "/drain",
			CreatedAt:  now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	repo := &stubEventRepo{}
	flushUC := eventcmd.NewFlushEvents(&stubTxMgr{}, repo)
	// 使用大间隔确保周期循环不会提前消费，专测 Stop(ctx) 同步排空能力。
	flusher := NewFlusher(w, flushUC, 3, time.Hour)
	flusher.Start()

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := flusher.Stop(stopCtx); err != nil {
		t.Fatalf("flusher stop failed: %v", err)
	}
	if w.PendingCount() != 0 {
		t.Fatalf("expected WAL completely drained on Stop return, pending=%d", w.PendingCount())
	}
	if got := repo.copied.Load(); got != 7 {
		t.Fatalf("expected all 7 events flushed before Stop returned, got %d", got)
	}
}
