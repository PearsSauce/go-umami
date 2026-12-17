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

func TestRingWALConcurrentAppendDuringCompactionPreservesAllEvents(t *testing.T) {
	dir := t.TempDir()
	walPath := filepath.Join(dir, "compact.wal")

	// 设置较小的 maxBytes（12 KiB，半满阈值 6 KiB）使 20 条事件触发锁外压缩且不触发上限拒绝。
	w, err := Open(walPath, 12288)
	if err != nil {
		t.Fatalf("open wal: %v", err)
	}

	makeEv := func(path string) eventdomain.NormalizedEvent {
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

	// 写入超过半容量（> 4096B）但小于上限（8192B）的事件，保证首次 ack 触发压缩且队列非空。
	var allIDs []uuid.UUID
	for i := 0; i < 20; i++ {
		ev := makeEv("/compact")
		allIDs = append(allIDs, ev.EventID)
		if err := w.Append(ev); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	batch, ack, err := w.DequeueBatch(5)
	if err != nil || len(batch) != 5 {
		t.Fatalf("dequeue 5: len=%d err=%v", len(batch), err)
	}

	done := make(chan error, 1)
	extra := makeEv("/concurrent-append")
	go func() {
		done <- w.Append(extra)
	}()
	if err := ack(); err != nil {
		t.Fatalf("ack compact: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("concurrent append: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(walPath, 12288)
	if err != nil {
		t.Fatalf("reopen wal: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	if reopened.PendingCount() != 16 {
		t.Fatalf("expected 16 remaining events (15 + 1 concurrent), got %d", reopened.PendingCount())
	}
	recovered, ack2, err := reopened.DequeueBatch(32)
	if err != nil || len(recovered) != 16 {
		t.Fatalf("dequeue recovered: len=%d err=%v", len(recovered), err)
	}
	seen := make(map[uuid.UUID]bool, len(recovered))
	for _, ev := range recovered {
		seen[ev.EventID] = true
	}
	for _, id := range allIDs[5:] {
		if !seen[id] {
			t.Fatalf("missing retained event %s after compaction", id)
		}
	}
	if !seen[extra.EventID] {
		t.Fatalf("missing concurrent appended event %s after compaction", extra.EventID)
	}
	if err := ack2(); err != nil {
		t.Fatalf("ack2: %v", err)
	}
}
