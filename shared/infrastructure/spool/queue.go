// Package spool 为异步批写提供有界内存缓冲和可选的本地持久化。
package spool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

const (
	attemptTimeout = 5 * time.Second
	maxRetryDelay  = 5 * time.Second
)

// Stats 的深度包含写库中及待重试的记录。累计值自进程启动起计算。
type Stats struct {
	Name                          string
	Capacity, Pending             int
	OldestAt                      time.Time
	FlushSuccesses, FlushFailures uint64
	Rejected, Dropped             uint64
	Persistent                    bool
}

// Queue 只允许一个消费者写入。写入函数须按记录 ID 幂等，连接中断时无法推断服务端是否已提交。
type Queue[T any] struct {
	name      string
	batchSize int
	interval  time.Duration
	write     func(context.Context, []T) (int, error)
	gate      chan struct{}
	disk      *journal

	mu       sync.Mutex
	rows     []entry[T]
	reserved int
	retry    int
	stats    Stats
	stopped  bool
	closed   bool
	cancel   context.CancelFunc
	done     chan struct{}
}

func New[T any](name string, capacity, batchSize int, interval time.Duration, write func(context.Context, []T) (int, error)) *Queue[T] {
	if capacity <= 0 || batchSize <= 0 || interval <= 0 {
		panic("spool: capacity, batch size and interval must be positive")
	}
	return &Queue[T]{
		name: name, batchSize: batchSize, interval: interval, write: write,
		gate: make(chan struct{}, 1), stats: Stats{Name: name, Capacity: capacity},
		rows: make([]entry[T], 0, min(batchSize, capacity)),
	}
}

func (q *Queue[T]) Enqueue(record T) bool {
	return q.EnqueueBatch([]T{record})
}

// EnqueueBatch 同一请求要么全部接收，要么全部拒绝，避免客户端重试时重复上报已入队的前缀。
func (q *Queue[T]) EnqueueBatch(records []T) bool {
	q.mu.Lock()
	if q.stopped || len(records) > q.stats.Capacity-len(q.rows)-q.reserved {
		q.stats.Dropped += uint64(len(records))
		q.mu.Unlock()
		return false
	}
	if q.disk == nil {
		now := time.Now().UTC()
		for _, record := range records {
			q.rows = append(q.rows, entry[T]{At: now, Record: record})
		}
		q.mu.Unlock()
		return true
	}

	// 在文件 I/O 前预留容量。队列已满时短链仍能立即返回，状态查询也无需等待磁盘同步。
	q.reserved += len(records)
	q.mu.Unlock()
	q.disk.mu.Lock()
	defer q.disk.mu.Unlock()
	q.mu.Lock()
	if q.stopped {
		q.reserved -= len(records)
		q.stats.Dropped += uint64(len(records))
		q.mu.Unlock()
		return false
	}
	q.mu.Unlock()
	now := time.Now().UTC()
	rows := make([]entry[T], len(records))
	for i, record := range records {
		rows[i] = entry[T]{At: now, Record: record}
	}
	err := q.appendDisk(rows)
	q.mu.Lock()
	q.reserved -= len(records)
	if err != nil {
		q.stats.Dropped += uint64(len(records))
		q.mu.Unlock()
		slog.Error("spool append failed", "queue", q.name, "error_type", fmt.Sprintf("%T", err))
		return false
	}
	q.rows = append(q.rows, rows...)
	q.mu.Unlock()
	return true
}

func (q *Queue[T]) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.stats
	s.Persistent = q.disk != nil
	s.Pending = len(q.rows)
	if s.Pending > 0 {
		s.OldestAt = q.rows[0].At
	}
	return s
}

func (q *Queue[T]) PendingCount() int     { return q.Stats().Pending }
func (q *Queue[T]) RejectedCount() uint64 { return q.Stats().Rejected }

// FlushOnce 每次最多处理一个批次。失败批次先于后续数据重试，写库期间允许继续入队。
func (q *Queue[T]) FlushOnce(ctx context.Context) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case q.gate <- struct{}{}:
		defer func() { <-q.gate }()
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return 0, os.ErrClosed
	}
	if q.retry == 0 {
		q.retry = min(len(q.rows), q.batchSize)
	}
	batch := make([]T, q.retry)
	for i := range batch {
		batch[i] = q.rows[i].Record
	}
	q.mu.Unlock()
	if len(batch) == 0 {
		return 0, nil
	}
	n, err := q.flush(ctx, batch)
	q.mu.Lock()
	if err != nil {
		q.stats.FlushFailures++
	} else {
		q.stats.FlushSuccesses++
	}
	q.mu.Unlock()
	return n, err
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

	if q.disk != nil {
		q.disk.mu.Lock()
		defer q.disk.mu.Unlock()
		// gate 排斥其它消费者，文件锁排斥追加，所有行在删除前保持稳定。
		if ackErr := q.ackDisk(q.rows[:len(batch)]); ackErr != nil {
			return n, fmt.Errorf("ack spool %s: %w", q.name, ackErr)
		}
	}
	q.mu.Lock()
	if err != nil {
		q.stats.Rejected++
	}
	// 已去重的记录可能没有新增行，确认数量必须按输入批次计算。
	clear(q.rows[:len(batch)])
	if len(batch) == len(q.rows) {
		q.rows = q.rows[:0]
	} else {
		q.rows = q.rows[len(batch):]
	}
	q.retry -= len(batch)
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

// stopAccepting 等待已开始的本地提交发布，随后拒绝所有尚未提交的入队请求。
func (q *Queue[T]) stopAccepting() (<-chan struct{}, bool) {
	if q.disk != nil {
		q.disk.mu.Lock()
		defer q.disk.mu.Unlock()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, false
	}
	q.stopped = true
	if q.cancel != nil {
		q.cancel()
	}
	return q.done, true
}

// Stop 先关闭接收并取消定时批刷，再使用停机预算重试尚未确认的批次。
func (q *Queue[T]) Stop(ctx context.Context) (err error) {
	done, active := q.stopAccepting()
	if !active {
		return nil
	}
	if q.disk != nil {
		// 停机预算耗尽后仍释放文件锁，未确认记录由下次启动恢复。
		defer func() {
			q.disk.mu.Lock()
			defer q.disk.mu.Unlock()
			q.mu.Lock()
			q.closed = true
			q.mu.Unlock()
			err = errors.Join(err, q.disk.db.Close())
		}()
	}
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
