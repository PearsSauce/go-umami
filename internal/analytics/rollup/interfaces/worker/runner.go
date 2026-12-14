package worker

import (
	"context"
	"log/slog"
	"time"

	rollupcmd "umami-go/internal/analytics/rollup/application/command"
)

// Runner 定期驱动 analytics.rollup 按安全水位增量推进；并发多副本通过数据库事务级 advisory lock 互斥。
type Runner struct {
	advance    *rollupcmd.AdvanceWatermarks
	interval   time.Duration
	maxBatches int32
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
				slog.Error("analytics rollup advance failed", "error", err)
				continue
			}
			if res.BatchesProcessed > 0 {
				slog.Info("analytics rollup advanced", "batches", res.BatchesProcessed, "events", res.EventsAggregated)
			}
		}
	}
}
