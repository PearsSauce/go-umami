package query

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"umami-go/internal/platform/health/domain"
	"umami-go/shared/infrastructure/database"
)

const Interval = 15 * time.Second

// Monitor 定时生成不可变快照。任意数量的页面或指标抓取均不额外触发数据库查询。
type Monitor struct {
	primary         database.TransactionManager
	replica         database.ReplicaTransactionManager
	repo            domain.RuntimeRepository
	source          domain.RuntimeSource
	latest          atomic.Pointer[domain.Snapshot]
	history         []*domain.Snapshot
	checked         time.Time
	status, version string
}

func NewMonitor(primary database.TransactionManager, replica database.ReplicaTransactionManager, repo domain.RuntimeRepository, source domain.RuntimeSource) *Monitor {
	return &Monitor{primary: primary, replica: replica, repo: repo, source: source}
}

func (m *Monitor) Latest() *domain.Snapshot { return m.latest.Load() }

func (m *Monitor) Run(ctx context.Context) {
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		m.sample(ctx, time.Now().UTC())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Monitor) sample(parent context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	s := m.source.Local()
	s.SampledAt = now
	var backlog domain.Backlog
	var lsn string
	err := database.RunReadTx(ctx, m.primary, func(txCtx context.Context) error {
		var err error
		backlog, lsn, err = m.repo.Backlog(txCtx)
		return err
	})
	if err == nil {
		s.Backlog = &backlog
		if s.ReplicaConfigured {
			var lag int64
			err := database.RunReplicaReadTx(ctx, m.replica, func(txCtx context.Context) error {
				var err error
				lag, err = m.repo.ReplicaLag(txCtx, lsn)
				return err
			})
			if err == nil && lag >= 0 {
				s.ReplicaLag = &lag
			}
		}
	}
	// 预检含完整迁移历史校验，频率低于队列采样。失败后下轮重试。
	if now.Sub(m.checked) >= domain.Window || m.status == "unknown" {
		m.status, m.version = m.source.DatabaseStatus(ctx)
		m.checked = now
	}
	if parent.Err() != nil {
		return
	}
	s.DatabaseStatus, s.TimescaleVersion = m.status, m.version
	for len(m.history) > 1 && now.Sub(m.history[1].SampledAt) >= domain.Window {
		m.history = m.history[1:]
	}
	domain.Evaluate(&s, m.history)
	var previous []domain.Alert
	if last := m.latest.Load(); last != nil {
		previous = last.Alerts
	}
	for _, a := range s.Alerts {
		if !slices.Contains(previous, a) {
			slog.Warn("runtime alert", "source", a.Source, "code", a.Code, "severity", a.Level)
		}
	}
	for _, a := range previous {
		if !slices.Contains(s.Alerts, a) {
			slog.Info("runtime alert cleared", "source", a.Source, "code", a.Code, "severity", a.Level)
		}
	}
	m.history = append(m.history, &s)
	m.latest.Store(&s)
}
