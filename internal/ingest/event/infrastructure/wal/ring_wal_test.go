package wal

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	eventdomain "umami-go/internal/ingest/event/domain"
)

func TestRingWALPersistRecoverDrainAndCapacityLimit(t *testing.T) {
	dir := t.TempDir()
	walPath := filepath.Join(dir, "lane1.wal")

	w, err := Open(walPath, 4096)
	if err != nil {
		t.Fatalf("open wal: %v", err)
	}

	sample := func(path string) eventdomain.NormalizedEvent {
		return eventdomain.NormalizedEvent{
			EventID:    uuid.New(),
			WebsiteID:  uuid.New(),
			SaltPeriod: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			SessionID:  uuid.New(),
			VisitID:    uuid.New(),
			EventType:  eventdomain.EventTypePageview,
			URLPath:    path,
			CreatedAt:  time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC),
		}
	}

	if err := w.Append(sample("/a"), sample("/b")); err != nil {
		t.Fatalf("append initial: %v", err)
	}
	if w.PendingCount() != 2 {
		t.Fatalf("expected 2 pending, got %d", w.PendingCount())
	}

	// 模拟进程重启：未 ack 时关闭重开必须完整恢复 2 条事件。
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = Open(walPath, 4096)
	if err != nil {
		t.Fatalf("reopen wal: %v", err)
	}
	defer func() { _ = w.Close() }()

	if w.PendingCount() != 2 {
		t.Fatalf("expected 2 recovered events after reopen, got %d", w.PendingCount())
	}

	batch, ack, err := w.DequeueBatch(10)
	if err != nil || len(batch) != 2 || batch[0].URLPath != "/a" || batch[1].URLPath != "/b" {
		t.Fatalf("unexpected dequeued batch: len=%d err=%v", len(batch), err)
	}
	if err := ack(); err != nil {
		t.Fatalf("ack failed: %v", err)
	}
	if w.PendingCount() != 0 {
		t.Fatalf("expected 0 pending after ack, got %d", w.PendingCount())
	}

	// 验证容量硬顶保护，防数据库长时间不可用时撑爆磁盘。
	hitFull := false
	for i := 0; i < 64; i++ {
		if err := w.Append(sample("/overflow")); errors.Is(err, eventdomain.ErrWALFull) {
			hitFull = true
			break
		}
	}
	if !hitFull {
		t.Fatalf("expected ErrWALFull when exceeding 4096-byte test cap")
	}
}
