package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	rollupcmd "umami-go/internal/analytics/rollup/application/command"
)

// Runner 定期驱动 analytics.rollup 按安全水位增量推进；并发多副本通过数据库事务级 advisory lock 互斥。
type Runner struct {
	advance    *rollupcmd.AdvanceWatermarks
	interval   time.Duration
	maxBatches int32

	mu     sync.Mutex
	cancel context.CancelFunc
	doneCh chan struct{}
}

func NewRunner(advance *rollupcmd.AdvanceWatermarks, interval time.Duration, maxBatches int32) *Runner {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	if maxBatches <= 0 {
		maxBatches = 50
	}
	return &Runner{
		advance:    advance,
		interval:   interval,
		maxBatches: maxBatches,
	}
}

func (r *Runner) RunOnce(ctx context.Context) (rollupcmd.AdvanceResult, error) {
	return r.advance.Handle(ctx, r.maxBatches)
}

// Start 启动后台周期汇总协程，需配合 Stop(ctx) 等待在途事务退出后再关闭数据库连接池。
func (r *Runner) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	r.cancel = cancel
	r.doneCh = doneCh
	go func() {
		defer close(doneCh)
		r.Run(loopCtx)
	}()
}

// Stop 停止后台汇总循环并在 ctx 时限内等待当前批次退出，避免连接池关闭时截断在途汇总事务。
func (r *Runner) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel := r.cancel
	doneCh := r.doneCh
	r.cancel = nil
	r.doneCh = nil
	r.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			res, err := r.RunOnce(ctx)
			if err != nil {
				if ctx.Err() == nil {
					slog.Error("analytics rollup advance failed", "error", err)
				}
				continue
			}
			if res.BatchesProcessed > 0 {
				slog.Info("analytics rollup advanced", "batches", res.BatchesProcessed, "events", res.EventsAggregated)
			}
		}
	}
}
