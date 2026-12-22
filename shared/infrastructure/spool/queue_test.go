package spool

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestInflightBatchReservesCapacityAndKeepsOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		offline := errors.New("offline")
		var attempts [][]int
		q := New("test", 4, 3, time.Hour, func(_ context.Context, rows []int) (int, error) {
			attempts = append(attempts, slices.Clone(rows))
			if len(attempts) == 1 {
				close(started)
				<-release
				return 0, offline
			}
			return len(rows), nil
		})
		if !q.EnqueueBatch([]int{1, 2}) {
			t.Fatal("initial enqueue")
		}
		result := make(chan error, 1)
		go func() {
			_, err := q.FlushOnce(t.Context())
			result <- err
		}()
		<-started
		if q.EnqueueBatch([]int{3, 4, 5}) || !q.EnqueueBatch([]int{3, 4}) || q.Enqueue(5) || q.PendingCount() != 4 {
			t.Fatal("capacity must include unconfirmed records and requests must be atomic")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := q.FlushOnce(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("second consumer must wait or time out: %v", err)
		}
		close(release)
		if err := <-result; !errors.Is(err, offline) {
			t.Fatal(err)
		}
		if err := q.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := [][]int{{1, 2}, {1, 2}, {3, 4}}
		if !slices.EqualFunc(attempts, want, slices.Equal[[]int]) || q.PendingCount() != 0 {
			t.Fatalf("attempts=%v pending=%d", attempts, q.PendingCount())
		}
	})
}

func TestBackgroundRecoversFromThirtySecondOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ids := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
		var attempts []time.Duration
		q := New("test", 10, 10, time.Second, func(_ context.Context, rows []int) (int, error) {
			if !slices.Equal(rows, ids) {
				t.Errorf("batch changed during retry: %v", rows)
			}
			elapsed := time.Since(start)
			attempts = append(attempts, elapsed)
			if elapsed < 30*time.Second {
				return 0, errors.New("offline")
			}
			return len(rows), nil
		})
		q.EnqueueBatch(ids)
		q.Start()
		time.Sleep(35 * time.Second)
		synctest.Wait()
		if len(attempts) < 3 || q.PendingCount() != 0 {
			t.Fatalf("missing retries or recovery: %v pending=%d", attempts, q.PendingCount())
		}
		for i := 1; i < len(attempts); i++ {
			if d := attempts[i] - attempts[i-1]; d != min(100*time.Millisecond<<(i-1), 5*time.Second) {
				t.Fatalf("retry schedule: %v", attempts)
			}
		}
		if err := q.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRowFailurePreservesUnconfirmedSuffix(t *testing.T) {
	var committed []int
	retry := &pgconn.PgError{Code: "40001"}
	offline := true
	q := New("test", 4, 4, time.Hour, func(_ context.Context, rows []int) (int, error) {
		if slices.Contains(rows, 3) {
			return 0, fmt.Errorf("write: %w", &pgconn.PgError{Code: "22001"})
		}
		if rows[0] == 4 && offline {
			return 0, retry
		}
		committed = append(committed, rows...)
		return len(rows), nil
	})
	q.EnqueueBatch([]int{1, 2, 3, 4})
	if n, err := q.FlushOnce(t.Context()); n != 2 || !errors.Is(err, retry) {
		t.Fatalf("expected 2 committed before retryable failure: n=%d err=%v", n, err)
	}
	if q.RejectedCount() != 1 || q.PendingCount() != 1 {
		t.Fatalf("rejected=%d pending=%d", q.RejectedCount(), q.PendingCount())
	}
	offline = false
	if err := q.Stop(t.Context()); err != nil || !slices.Equal(committed, []int{1, 2, 4}) {
		t.Fatalf("committed=%v err=%v", committed, err)
	}
}

func TestStopRetriesUntilDeadlineAndDrainsAfterZeroWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offline := true
		var batches []int
		q := New("test", 3, 1, time.Hour, func(_ context.Context, rows []int) (int, error) {
			batches = append(batches, rows[0])
			if offline {
				return 0, errors.New("offline")
			}
			return 0, nil
		})
		q.Start()
		q.EnqueueBatch([]int{1, 2, 3})
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		if err := q.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) || q.PendingCount() != 3 {
			t.Fatalf("expected 3 unconfirmed at deadline: pending=%d err=%v", q.PendingCount(), err)
		}
		offline = false
		if err := q.Stop(t.Context()); err != nil || q.PendingCount() != 0 || q.Enqueue(4) {
			t.Fatalf("incomplete drain: pending=%d err=%v", q.PendingCount(), err)
		}
		if !slices.Equal(batches, []int{1, 1, 1, 2, 3}) {
			t.Fatalf("unexpected drain attempts: %v", batches)
		}
	})
}
