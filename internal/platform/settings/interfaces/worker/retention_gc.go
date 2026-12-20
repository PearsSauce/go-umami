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
	defaultInitialDelay    = 2 * time.Minute
	defaultGCInterval      = 6 * time.Hour
	defaultCatchUpInterval = 5 * time.Minute
)

// RetentionGCWorker 周期性根据运行期配置 default_data_retention_days 清理过期事件、汇总、错误与性能样本。
// 每次执行均通过 config.Source 实时读取保留天数，修改运行期配置后自动按新窗口生效（通则 §10.2）；
// 当单轮触达批次上限（HasMore=true）时自适应缩短为 5 分钟追平间隔，避免高流量实例清理滞后。
type RetentionGCWorker struct {
	source          config.Source[settingsdomain.RuntimeSettings]
	purger          settingsdomain.RetentionPurger
	initialDelay    time.Duration
	interval        time.Duration
	catchUpInterval time.Duration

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
	catchUp := defaultCatchUpInterval
	if catchUp > interval {
		catchUp = interval
	}
	return &RetentionGCWorker{
		source:          source,
		purger:          purger,
		initialDelay:    initialDelay,
		interval:        interval,
		catchUpInterval: catchUp,
	}
}

// WithCatchUpInterval 覆盖 HasMore 追平间隔，供单测验证自适应调度行为。
func (w *RetentionGCWorker) WithCatchUpInterval(d time.Duration) *RetentionGCWorker {
	if d > 0 {
		w.catchUpInterval = d
	}
	return w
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
	if report.LockSkipped {
		slog.Info("retention gc skipped: advisory lock held by another worker")
		return report, nil
	}
	if report.EventsDeleted > 0 || report.RollupsDeleted > 0 || report.DailyRowsFolded > 0 ||
		report.TelemetryRows > 0 || report.VitalsRows > 0 || report.SessionSeqDeleted > 0 ||
		report.AuthSessionsDeleted > 0 || report.AuthAuditsDeleted > 0 || report.LinkHitsDeleted > 0 ||
		report.StepUpTicketsDeleted > 0 {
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
			"auth_sessions_deleted", report.AuthSessionsDeleted,
			"auth_audits_deleted", report.AuthAuditsDeleted,
			"link_hits_deleted", report.LinkHitsDeleted,
			"step_up_tickets_deleted", report.StepUpTicketsDeleted,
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

// Run 在 Fx 生命周期内后台周期运行，进程优雅停机时随 ctx 取消立即退出；
// 单轮报告 HasMore=true 且未被锁跳过时，自动以较短 catchUpInterval 连续追平过期积压。
func (w *RetentionGCWorker) Run(ctx context.Context) {
	timer := time.NewTimer(w.initialDelay)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			rep, err := w.RunOnce(ctx, time.Now().UTC())
			nextWait := w.interval
			if err == nil && rep.HasMore && !rep.LockSkipped && w.catchUpInterval > 0 {
				nextWait = w.catchUpInterval
			}
			timer.Reset(nextWait)
		}
	}
}
