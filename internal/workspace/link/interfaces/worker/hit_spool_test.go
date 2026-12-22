package worker

import (
	"context"
	"slices"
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

func (m *stubTxMgr) Begin(context.Context) (database.Transaction, error) { return &stubTx{}, nil }
func (m *stubTxMgr) BeginReadOnly(context.Context) (database.Transaction, error) {
	return &stubTx{}, nil
}

type stubLinkRepo struct {
	linkdomain.Repository
	batches []int
	hits    []uuid.UUID
}

func (r *stubLinkRepo) RecordLinkHits(_ context.Context, hits []linkdomain.LinkHit) (int64, error) {
	r.batches = append(r.batches, len(hits))
	for _, h := range hits {
		r.hits = append(r.hits, h.ID)
	}
	return int64(len(hits)), nil
}

func TestHitSpoolStopDrainsMultiBatchQueue(t *testing.T) {
	repo := &stubLinkRepo{}
	flushUC := linkcmd.NewFlushLinkHits(&stubTxMgr{}, repo)
	spool := NewHitSpool(flushUC, time.Hour)
	spool.Start()

	linkID := uuid.New()
	siteID := uuid.New()
	ids := make([]uuid.UUID, 600)
	for i := range ids {
		ids[i] = uuid.New()
		if !spool.Enqueue(linkdomain.LinkHit{
			ID:        ids[i],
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
	if !slices.Equal(repo.hits, ids) {
		t.Fatalf("drain lost or reordered hits, got %d records", len(repo.hits))
	}
	if !slices.Equal(repo.batches, []int{256, 256, 88}) {
		t.Fatalf("unexpected batch sizes: %v", repo.batches)
	}
}
