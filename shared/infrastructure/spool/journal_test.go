package spool

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bolt "go.etcd.io/bbolt"
	bolterrors "go.etcd.io/bbolt/errors"
)

func openJournalTest[T any](t *testing.T, dir string, capacity, batchSize int, write func(context.Context, []T) (int, error)) *Queue[T] {
	t.Helper()
	q, err := Open("test", capacity, batchSize, time.Hour, write, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.disk.db.Close() })
	return q
}

func noDrain(t *testing.T, q interface{ Stop(context.Context) error }) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := q.Stop(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected unconfirmed records, got %v", err)
	}
}

func TestJournalCrashAndCapacityChange(t *testing.T) {
	write := func(_ context.Context, records []int) (int, error) { return len(records), nil }
	if dir := os.Getenv("UMAMI_TEST_CRASH_SPOOL"); dir != "" {
		q := openJournalTest(t, dir, 3, 1, write)
		if !q.EnqueueBatch([]int{1, 2, 3}) {
			t.Fatal("batch refused")
		}
		if n, err := q.FlushOnce(t.Context()); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		os.Exit(23)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalCrashAndCapacityChange$")
	cmd.Env = append(os.Environ(), "UMAMI_TEST_CRASH_SPOOL="+dir)
	out, err := cmd.CombinedOutput()
	var failed *exec.ExitError
	if !errors.As(err, &failed) || failed.ExitCode() != 23 {
		t.Fatalf("crash fixture: %v %s", err, out)
	}
	var recovered []int
	q := openJournalTest(t, dir, 1, 1, func(_ context.Context, rows []int) (int, error) {
		recovered = append(recovered, rows...)
		return 0, nil // 重放时已去重的数据仍需要确认。
	})
	if stats := q.Stats(); !stats.Persistent || stats.Pending != 2 || stats.Capacity != 1 || stats.OldestAt.IsZero() {
		t.Fatal(stats)
	}
	if second, err := Open("test", 2, 1, time.Hour, write, dir); second != nil || !errors.Is(err, bolterrors.ErrTimeout) {
		t.Fatalf("missing exclusive lock: %v", err)
	}
	if q.Enqueue(4) || q.Stats().Dropped != 1 {
		t.Fatal("shrunk queue accepted new data")
	}
	if err := q.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(recovered, []int{2, 3}) || q.Stats().FlushSuccesses != 2 || !q.Stats().OldestAt.IsZero() {
		t.Fatal(recovered, q.Stats())
	}
	if pending := openJournalTest(t, dir, 1, 1, write).PendingCount(); pending != 0 {
		t.Fatal("acknowledged records reappeared")
	}
}

func TestJournalAppendIsAtomic(t *testing.T) {
	dir := t.TempDir()
	var saved []float64
	write := func(_ context.Context, rows []float64) (int, error) {
		saved = append(saved, rows...)
		return len(rows), nil
	}
	q := openJournalTest(t, dir, 4, 4, write)
	if !q.Enqueue(1) || q.EnqueueBatch([]float64{2, math.NaN(), 3}) || !q.Enqueue(4) {
		t.Fatal(q.Stats())
	}
	before := q.Stats()
	if before.Dropped != 3 || before.Pending != 2 {
		t.Fatal(before)
	}
	noDrain(t, q)
	if _, err := q.FlushOnce(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatal("stale writer reused after journal closed", err)
	}
	q = openJournalTest(t, dir, 4, 4, write)
	if !before.OldestAt.Equal(q.Stats().OldestAt) {
		t.Fatal("record ages reset after restart")
	}
	if err := q.Stop(t.Context()); err != nil || !slices.Equal(saved, []float64{1, 4}) {
		t.Fatal(saved, err)
	}
}

func TestJournalPermanentFailureCommitsOnlyPrefix(t *testing.T) {
	dir := t.TempDir()
	offline := errors.New("offline")
	var saved []int
	q := openJournalTest(t, dir, 4, 4, func(_ context.Context, rows []int) (int, error) {
		if slices.Contains(rows, 3) {
			return 0, &pgconn.PgError{Code: "23514"}
		}
		if rows[0] == 4 {
			return 0, offline
		}
		saved = append(saved, rows...)
		return len(rows), nil
	})
	if !q.EnqueueBatch([]int{1, 2, 3, 4}) {
		t.Fatal("enqueue")
	}
	if n, err := q.FlushOnce(t.Context()); n != 2 || !errors.Is(err, offline) {
		t.Fatal(n, err)
	}
	if s := q.Stats(); s.Pending != 1 || s.FlushFailures != 1 || s.Rejected != 1 || s.Dropped != 0 {
		t.Fatal(s)
	}
	noDrain(t, q)
	q = openJournalTest(t, dir, 4, 4, func(_ context.Context, rows []int) (int, error) {
		saved = append(saved, rows...)
		return len(rows), nil
	})
	if err := q.Stop(t.Context()); err != nil || !slices.Equal(saved, []int{1, 2, 4}) {
		t.Fatal(saved, err)
	}
}

func TestJournalAcknowledgementFailure(t *testing.T) {
	dir := t.TempDir()
	var q *Queue[int]
	q = openJournalTest(t, dir, 2, 2, func(_ context.Context, rows []int) (int, error) {
		if err := q.disk.db.Close(); err != nil {
			t.Fatal(err)
		}
		return len(rows), nil
	})
	if !q.Enqueue(77) {
		t.Fatal("enqueue")
	}
	if n, err := q.FlushOnce(t.Context()); n != 1 || err == nil || q.PendingCount() != 1 {
		t.Fatal(n, err, q.Stats())
	}
	if q.Enqueue(88) || q.Stats().Dropped != 1 {
		t.Fatal("unwritable journal accepted record")
	}
	q = openJournalTest(t, dir, 2, 2, func(_ context.Context, rows []int) (int, error) {
		if !slices.Equal(rows, []int{77}) {
			t.Fatal(rows)
		}
		return 0, nil
	})
	if q.PendingCount() != 1 {
		t.Fatal(q.Stats())
	}
	if err := q.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestJournalCorruptionBlocksRecovery(t *testing.T) {
	dir := t.TempDir()
	write := func(_ context.Context, rows []int) (int, error) { return len(rows), nil }
	q := openJournalTest(t, dir, 2, 2, write)
	if !q.EnqueueBatch([]int{1, 2}) {
		t.Fatal("enqueue")
	}
	if err := q.disk.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(q.disk.bucket)
		k, v := b.Cursor().First()
		corrupt := slices.Clone(v)
		corrupt[len(corrupt)-1] ^= 1
		return b.Put(slices.Clone(k), corrupt)
	}); err != nil {
		t.Fatal(err)
	}
	noDrain(t, q)
	for range 2 {
		if reopened, err := Open("test", 2, 2, time.Second, write, dir); err == nil || reopened != nil {
			t.Fatal("corrupt journal silently discarded")
		}
	}
}

func TestJournalConcurrentFlushAndAdmission(t *testing.T) {
	const total = 64
	dir := t.TempDir()
	var saved []int
	q := openJournalTest(t, dir, total, 5, func(_ context.Context, rows []int) (int, error) {
		saved = append(saved, rows...)
		return len(rows), nil
	})
	var group sync.WaitGroup
	for i := range total / 2 {
		group.Go(func() {
			if !q.EnqueueBatch([]int{2 * i, 2*i + 1}) {
				t.Error("enqueue")
			}
			if _, err := q.FlushOnce(t.Context()); err != nil {
				t.Error(err)
			}
			_ = q.Stats()
		})
	}
	group.Wait()
	if err := q.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(saved) != total {
		t.Fatal(saved)
	}
	for i := 0; i < total; i += 2 {
		if saved[i]%2 != 0 || saved[i+1] != saved[i]+1 {
			t.Fatalf("batch order changed: %v", saved)
		}
	}
	slices.Sort(saved)
	for i, v := range saved {
		if i != v {
			t.Fatal(saved)
		}
	}
}

func TestFullJournalNeverWaitsForDisk(t *testing.T) {
	q := openJournalTest(t, t.TempDir(), 1, 1, func(_ context.Context, rows []int) (int, error) { return len(rows), nil })
	if !q.Enqueue(1) {
		t.Fatal("enqueue")
	}
	q.disk.mu.Lock()
	defer q.disk.mu.Unlock()
	done := make(chan bool, 1)
	go func() { done <- q.Enqueue(2) }()
	select {
	case ok := <-done:
		if ok || q.Stats().Dropped != 1 {
			t.Fatal("full queue accounting")
		}
	case <-time.After(time.Second):
		t.Fatal("full queue blocked on file lock")
	}
}
