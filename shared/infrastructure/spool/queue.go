// Package spool 为异步批写提供有界内存缓冲。未确认数据只在进程存活期间保留。
package spool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	attemptTimeout = 5 * time.Second
	maxRetryDelay  = 5 * time.Second
)

// Queue 只允许一个消费者写入。写入函数须按记录 ID 幂等，连接中断时无法推断服务端是否已提交。
type Queue[T any] struct {
	name      string
	batchSize int
	interval  time.Duration
	write     func(context.Context, []T) (int, error)
	gate      chan struct{}

	mu       sync.Mutex
	ready    chan T
	pending  []T
	rejected uint64
	stopped  bool
	cancel   context.CancelFunc
	done     chan struct{}
}

func New[T any](name string, capacity, batchSize int, interval time.Duration, write func(context.Context, []T) (int, error)) *Queue[T] {
	if capacity <= 0 || batchSize <= 0 || interval <= 0 {
		panic("spool: capacity, batch size and interval must be positive")
	}
	return &Queue[T]{
		name: name, batchSize: batchSize, interval: interval, write: write,
		gate: make(chan struct{}, 1), ready: make(chan T, capacity),
	}
}

func (q *Queue[T]) Enqueue(record T) bool {
	return q.EnqueueBatch([]T{record})
}

// EnqueueBatch 同一请求要么全部接收，要么全部拒绝，避免客户端重试时重复上报已入队的前缀。
func (q *Queue[T]) EnqueueBatch(records []T) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped || len(records) > cap(q.ready)-len(q.ready)-len(q.pending) {
		return false
	}
	for _, record := range records {
		q.ready <- record
	}
	return true
}

func (q *Queue[T]) PendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ready) + len(q.pending)
}

func (q *Queue[T]) RejectedCount() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.rejected
}

// FlushOnce 每次最多处理一个批次。失败批次先于后续数据重试，写库期间允许继续入队。
func (q *Queue[T]) FlushOnce(ctx context.Context) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case q.gate <- struct{}{}:
		defer func() { <-q.gate }()
	}

	q.mu.Lock()
	if len(q.pending) == 0 && len(q.ready) > 0 {
		q.pending = make([]T, min(len(q.ready), q.batchSize))
		for i := range q.pending {
			q.pending[i] = <-q.ready
		}
	}
	batch := q.pending
	q.mu.Unlock()
	if len(batch) == 0 {
		return 0, nil
	}
	return q.flush(ctx, batch)
}

func (q *Queue[T]) flush(ctx context.Context, batch []T) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := q.write(ctx, batch)
	if err != nil {
		var state interface{ SQLState() string }
		if !errors.As(err, &state) || !recordError(state.SQLState()) {
			return 0, err
		}
		// 只对确定的记录约束错误进行二分。先确认左半批次，右半批次失败时保留未确认的后缀。
		if len(batch) > 1 {
			mid := len(batch) / 2
			left, leftErr := q.flush(ctx, batch[:mid:mid])
			if leftErr != nil {
				return left, leftErr
			}
			right, rightErr := q.flush(ctx, batch[mid:])
			return left + right, rightErr
		}
		n = 0
		slog.Error("spool rejected invalid record", "queue", q.name, "code", state.SQLState())
	}

	q.mu.Lock()
	if err != nil {
		q.rejected++
	}
	// 已去重的记录可能没有新增行，确认数量必须按输入批次计算。
	clear(batch)
	q.pending = q.pending[len(batch):]
	q.mu.Unlock()
	return n, nil
}

func recordError(code string) bool {
	switch code {
	case "22001", "22003", "22021", "22P02", "22P05", "23503", "23514":
		return true
	default:
		return false
	}
}

func (q *Queue[T]) Start() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.done != nil || q.stopped {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel = cancel
	q.done = make(chan struct{})
	go func() {
		defer close(q.done)
		q.run(ctx, false)
	}()
}

// Stop 先关闭接收并取消定时批刷，再使用停机预算重试尚未确认的批次。
func (q *Queue[T]) Stop(ctx context.Context) error {
	q.mu.Lock()
	q.stopped = true
	done := q.done
	if q.cancel != nil {
		q.cancel()
	}
	q.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if _, bounded := ctx.Deadline(); !bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, attemptTimeout)
		defer cancel()
	}
	q.run(ctx, true)
	if remaining := q.PendingCount(); remaining > 0 {
		return fmt.Errorf("drain %s: %d pending: %w", q.name, remaining, ctx.Err())
	}
	return nil
}

func (q *Queue[T]) run(ctx context.Context, drain bool) {
	delay := q.interval
	if drain {
		delay = 0
	}
	var retry time.Duration
	for !drain || q.PendingCount() > 0 {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		if ctx.Err() != nil {
			return
		}
		attempt, cancel := context.WithTimeout(ctx, attemptTimeout)
		_, err := q.FlushOnce(attempt)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			retry = min(maxRetryDelay, max(100*time.Millisecond, 2*retry))
			delay = retry
			// 数据库错误原文可能含有采集载荷，日志只保留错误类型。
			slog.Warn("spool batch pending retry", "queue", q.name, "pending", q.PendingCount(),
				"retry_after", retry, "error_type", fmt.Sprintf("%T", err))
			continue
		}
		retry = 0
		delay = q.interval
		if drain || q.PendingCount() >= q.batchSize {
			delay = 0
		}
	}
}
