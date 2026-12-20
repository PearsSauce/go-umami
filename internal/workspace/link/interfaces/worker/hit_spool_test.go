package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/database"
)

type stubTx struct{ database.Transaction }

func (s *stubTx) Commit(context.Context) error   { return nil }
func (s *stubTx) Rollback(context.Context) error { return nil }

type stubTxMgr struct{}

func (m *stubTxMgr) Begin(context.Context) (database.Transaction, error)         { return &stubTx{}, nil }
func (m *stubTxMgr) BeginReadOnly(context.Context) (database.Transaction, error) { return &stubTx{}, nil }

type stubLinkRepo struct {
	linkdomain.Repository
	incCalls   atomic.Int64
	incTotal   atomic.Int64
	copiedHits atomic.Int64
}

func (r *stubLinkRepo) ListExistingLinkIDs(_ context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return ids, nil
}

func (r *stubLinkRepo) IncrementLinkHitCountBy(_ context.Context, _ uuid.UUID, delta int64) error {
	r.incCalls.Add(1)
	r.incTotal.Add(delta)
	return nil
}

func (r *stubLinkRepo) CopyLinkHits(_ context.Context, hits []linkdomain.LinkHit) (int64, error) {
	r.copiedHits.Add(int64(len(hits)))
	return int64(len(hits)), nil
}

func TestHitSpoolStopDrainsMultiBatchQueue(t *testing.T) {
	repo := &stubLinkRepo{}
	flushUC := linkcmd.NewFlushLinkHits(&stubTxMgr{}, repo)
	spool := NewHitSpool(flushUC, time.Hour)
	spool.Start()

	linkID := uuid.New()
	siteID := uuid.New()
	const totalHits = 600 // 超过单批 256 上限，验证 Stop 循坏完整排空全部 3 个批次。
	for i := 0; i < totalHits; i++ {
		if !spool.Enqueue(linkdomain.LinkHit{
			ID:        uuid.New(),
			LinkID:    linkID,
			WebsiteID: siteID,
			CreatedAt: time.Now().UTC(),
		}) {
			t.Fatalf("enqueue failed at %d", i)
		}
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := spool.Stop(stopCtx); err != nil {
		t.Fatalf("hit spool stop failed: %v", err)
	}
	if spool.PendingCount() != 0 {
		t.Fatalf("expected 0 pending hits after Stop, got %d", spool.PendingCount())
	}
	if repo.incTotal.Load() != totalHits || repo.copiedHits.Load() != totalHits {
		t.Fatalf("expected %d hits flushed, got inc=%d copied=%d", totalHits, repo.incTotal.Load(), repo.copiedHits.Load())
	}
	// 600 次同链接命中被聚合为 3 次单行计数增量（256 + 256 + 88），而非 600 次串行更新。
	if repo.incCalls.Load() != 3 {
		t.Fatalf("expected 3 aggregated increment updates, got %d", repo.incCalls.Load())
	}
}
