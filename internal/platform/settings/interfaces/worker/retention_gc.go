package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/infrastructure/config"
)

const (
	defaultInitialDelay = 2 * time.Minute
	defaultGCInterval   = 6 * time.Hour
)

// RetentionGCWorker 周期性根据运行期配置 default_data_retention_days 清理过期事件、汇总、错误与性能样本。
// 每次执行均通过 config.Source 实时读取保留天数，修改运行期配置后自动按新窗口生效（通则 §10.2）。
type RetentionGCWorker struct {
	source       config.Source[settingsdomain.RuntimeSettings]
	purger       settingsdomain.RetentionPurger
	initialDelay time.Duration
	interval     time.Duration

	mu     sync.Mutex
	cancel context.CancelFunc
	doneCh chan struct{}
}

// NewRetentionGCWorker 构造数据保留期 GC Worker。
func NewRetentionGCWorker(
	source config.Source[settingsdomain.RuntimeSettings],
	purger settingsdomain.RetentionPurger,
	initialDelay, interval time.Duration,
) *RetentionGCWorker {
	if initialDelay <= 0 {
		initialDelay = defaultInitialDelay
	}
	if interval <= 0 {
		interval = defaultGCInterval
	}
	return &RetentionGCWorker{
		source:       source,
		purger:       purger,
		initialDelay: initialDelay,
		interval:     interval,
	}
}

// RunOnce 立即按当前运行期配置的分层保留策略执行一轮过期数据清理与日汇总折叠。
func (w *RetentionGCWorker) RunOnce(ctx context.Context, now time.Time) (settingsdomain.RetentionGCReport, error) {
	if w == nil || w.purger == nil {
		return settingsdomain.RetentionGCReport{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cfg := settingsdomain.DefaultRuntimeSettings()
	if w.source != nil {
		cfg = w.source()
	}
	policy := settingsdomain.BuildRetentionPolicy(cfg, now)
	report, err := w.purger.RunRetentionPurge(ctx, policy)
	if err != nil {
		slog.Warn("retention gc run failed",
			"detail_days", policy.DetailRetentionDays,
			"summary_days", policy.SummaryRetentionDays,
			"detail_cutoff", policy.DetailCutoff.Format(time.RFC3339),
			"error", err,
		)
		return report, err
	}
	if report.EventsDeleted > 0 || report.RollupsDeleted > 0 || report.DailyRowsFolded > 0 ||
		report.TelemetryRows > 0 || report.VitalsRows > 0 || report.SessionSeqDeleted > 0 {
		slog.Info("retention gc completed",
			"detail_days", policy.DetailRetentionDays,
			"summary_days", policy.SummaryRetentionDays,
			"hourly_days", policy.HourlyRetentionDays,
			"effective_detail_cutoff", report.EffectiveDetailCutoff.Format(time.RFC3339),
			"unprocessed_watermark_cap", report.UnprocessedWatermarkCap,
			"backfilled_daily_rows", report.BackfilledDailyRows,
			"events_deleted", report.EventsDeleted,
			"session_seq_deleted", report.SessionSeqDeleted,
			"dim_rows_deleted", report.DimRowsDeleted,
			"visit_rows_deleted", report.VisitRowsDeleted,
			"hourly_rows_deleted", report.HourlyRowsDeleted,
			"daily_rows_folded", report.DailyRowsFolded,
			"telemetry_deleted", report.TelemetryRows,
			"vitals_deleted", report.VitalsRows,
			"has_more", report.HasMore,
		)
	}
	return report, nil
}

// Start 启动后台保留期 GC 协程，需配合 Stop(ctx) 确保在途清理事务在连接池关闭前安全退出。
func (w *RetentionGCWorker) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	w.cancel = cancel
	w.doneCh = doneCh
	go func() {
		defer close(doneCh)
		w.Run(loopCtx)
	}()
}

// Stop 取消后台保留期 GC 循环并阻塞等待当前批次安全退出。
func (w *RetentionGCWorker) Stop(ctx context.Context) error {
	w.mu.Lock()
	cancel := w.cancel
	doneCh := w.doneCh
	w.cancel = nil
	w.doneCh = nil
	w.mu.Unlock()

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

// Run 在 Fx 生命周期内后台周期运行，进程优雅停机时随 ctx 取消立即退出。
func (w *RetentionGCWorker) Run(ctx context.Context) {
	delayTimer := time.NewTimer(w.initialDelay)
	defer delayTimer.Stop()

	select {
	case <-ctx.Done():
		return
	case <-delayTimer.C:
		_, _ = w.RunOnce(ctx, time.Now().UTC())
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = w.RunOnce(ctx, time.Now().UTC())
		}
	}
}
