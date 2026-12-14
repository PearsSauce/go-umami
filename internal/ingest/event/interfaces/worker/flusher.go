package worker

import (
	"context"
	"log/slog"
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
	if err != nil || len(batch) == 0 {
		return 0, err
	}
	n, err := f.flushUC.Handle(ctx, batch)
	if err != nil {
		if r, ok := f.buffer.(releaser); ok {
			r.ReleaseInFlight()
		}
		return 0, err
	}
	if err := ack(); err != nil {
		return n, err
	}
	return n, nil
}

// Run 启动周期批刷循环，在 ctx 取消前尽可能排空本地 WAL。
func (f *Flusher) Run(ctx context.Context) {
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			for f.buffer.PendingCount() > 0 {
				if _, err := f.FlushOnce(drainCtx); err != nil {
					slog.Error("ingest flusher drain failed", "error", err)
					break
				}
			}
			cancel()
			return
		case <-ticker.C:
			for f.buffer.PendingCount() > 0 {
				if _, err := f.FlushOnce(ctx); err != nil {
					slog.Error("ingest flusher batch failed", "error", err)
					break
				}
			}
		}
	}
}
