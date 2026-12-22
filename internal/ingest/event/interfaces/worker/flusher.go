package worker

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
)

type releaser interface {
	ReleaseInFlight()
}

// Flusher 定期将本地环形 WAL 中积攒的事件成批交由 FlushEvents 用例原子落库。
type Flusher struct {
	buffer    eventdomain.EventBuffer
	flushUC   *eventcmd.FlushEvents
	batchSize int
	interval  time.Duration

	successes, failures atomic.Uint64
	mu                  sync.Mutex
	cancel              context.CancelFunc
	doneCh              chan struct{}
}

func NewFlusher(buffer eventdomain.EventBuffer, flushUC *eventcmd.FlushEvents, batchSize int, interval time.Duration) *Flusher {
	if batchSize <= 0 {
		batchSize = 1000
	}
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	return &Flusher{
		buffer:    buffer,
		flushUC:   flushUC,
		batchSize: batchSize,
		interval:  interval,
	}
}

// FlushOnce 执行单次批刷，供周期循环、优雅停机排空与集成测试直接调用。
func (f *Flusher) FlushOnce(ctx context.Context) (int64, error) {
	batch, ack, err := f.buffer.DequeueBatch(f.batchSize)
	if err != nil {
		f.failures.Add(1)
		return 0, err
	}
	if len(batch) == 0 {
		return 0, err
	}
	n, err := f.flushUC.Handle(ctx, batch)
	if err != nil {
		f.failures.Add(1)
		if r, ok := f.buffer.(releaser); ok {
			r.ReleaseInFlight()
		}
		return 0, err
	}
	if err := ack(); err != nil {
		f.failures.Add(1)
		return n, err
	}
	f.successes.Add(1)
	return n, nil
}

// Start 启动后台周期批刷协程，需配合 Stop(ctx) 确保停机排空完成后再关闭 WAL 与数据库连接池。
func (f *Flusher) Start() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancel != nil {
		return
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	f.cancel = cancel
	f.doneCh = doneCh
	go func() {
		defer close(doneCh)
		f.loop(loopCtx)
	}()
}

// Stop 停止后台周期循环并等待当前批刷退出，随后在 ctx 时限内排空本地环形 WAL 剩余事件。
// 违约表现：若不等待 doneCh 直接返回，Fx 将先关闭 WAL 文件句柄与 pgxpool 导致排空失败。
func (f *Flusher) Stop(ctx context.Context) error {
	f.mu.Lock()
	cancel := f.cancel
	doneCh := f.doneCh
	f.cancel = nil
	f.doneCh = nil
	f.mu.Unlock()

	if cancel != nil {
		cancel()
		select {
		case <-doneCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.drainPending(ctx)
}

func (f *Flusher) loop(ctx context.Context) {
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for f.buffer.PendingCount() > 0 {
				if ctx.Err() != nil {
					return
				}
				if _, err := f.FlushOnce(ctx); err != nil {
					slog.Error("ingest flusher batch failed", "error", err)
					break
				}
			}
		}
	}
}

func (f *Flusher) drainPending(ctx context.Context) error {
	for f.buffer.PendingCount() > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := f.FlushOnce(ctx); err != nil {
			slog.Error("ingest flusher drain failed", "error", err)
			return err
		}
	}
	return nil
}

// Run 启动周期批刷循环，在 ctx 取消前尽可能排空本地 WAL，供独立测试或非 Fx 调用方使用。
func (f *Flusher) Run(ctx context.Context) {
	f.loop(ctx)
	drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = f.drainPending(drainCtx)
}

func (f *Flusher) FlushCounts() (successes, failures uint64) {
	return f.successes.Load(), f.failures.Load()
}
