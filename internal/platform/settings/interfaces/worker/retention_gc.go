package worker

import (
	"context"
	"log/slog"
	"time"

	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/infrastructure/config"
)

const (
	defaultInitialDelay = 2 * time.Minute
	defaultGCInterval   = 6 * time.Hour
)

// RetentionGCWorker 周期性根据运行期配置 default_data_retention_days 清理过期事件、汇总、错误、性能与录屏大对象。
// 每次执行均通过 config.Source 实时读取保留天数，修改运行期配置后自动按新窗口生效（通则 §10.2）。
type RetentionGCWorker struct {
	source       config.Source[settingsdomain.RuntimeSettings]
	purger       settingsdomain.RetentionPurger
	initialDelay time.Duration
	interval     time.Duration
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

// RunOnce 立即按当前运行期配置的保留天数执行一轮数据与孤儿对象清理。
func (w *RetentionGCWorker) RunOnce(ctx context.Context, now time.Time) (settingsdomain.RetentionGCReport, error) {
	if w == nil || w.purger == nil {
		return settingsdomain.RetentionGCReport{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	days := settingsdomain.DefaultRuntimeSettings().DefaultDataRetentionDays
	if w.source != nil {
		if configured := w.source().DefaultDataRetentionDays; configured >= 7 && configured <= 3650 {
			days = configured
		}
	}
	cutoff := now.UTC().AddDate(0, 0, -days)
	report, err := w.purger.RunRetentionPurge(ctx, cutoff)
	if err != nil {
		slog.Warn("retention gc run failed", "retention_days", days, "cutoff", cutoff.Format(time.RFC3339), "error", err)
		return report, err
	}
	if report.EventsDeleted > 0 || report.RollupsDeleted > 0 || report.RecordingsRows > 0 ||
		report.TelemetryRows > 0 || report.VitalsRows > 0 || report.BlobsDeleted > 0 {
		slog.Info("retention gc completed",
			"retention_days", days,
			"cutoff", cutoff.Format(time.RFC3339),
			"events_deleted", report.EventsDeleted,
			"rollups_deleted", report.RollupsDeleted,
			"recordings_deleted", report.RecordingsRows,
			"telemetry_deleted", report.TelemetryRows,
			"vitals_deleted", report.VitalsRows,
			"blobs_deleted", report.BlobsDeleted,
			"blob_errors", report.BlobDeleteError,
		)
	}
	return report, nil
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
