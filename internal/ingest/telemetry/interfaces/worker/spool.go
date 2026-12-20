package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
)

const (
	defaultSpoolCap   = 4096
	defaultMaxBatch   = 128
	defaultFlushEvery = 400 * time.Millisecond
)

// Spool 承载泳道 3 异步有界错误缓冲队列，解耦公开采集入口与数据库写事务（规范 §4.3）。
type Spool struct {
	flush    *telecmd.FlushTelemetry
	queue    chan teledomain.ErrorRecord
	interval time.Duration

	mu     sync.Mutex
	stopCh chan struct{}
	doneCh chan struct{}
}

func NewSpool(flush *telecmd.FlushTelemetry, interval time.Duration) *Spool {
	if interval <= 0 {
		interval = defaultFlushEvery
	}
	return &Spool{
		flush:    flush,
		queue:    make(chan teledomain.ErrorRecord, defaultSpoolCap),
		interval: interval,
	}
}

// Enqueue 非阻塞投递错误记录，队列满时返回 false 交由入口返回 503 防止内存失控。
func (s *Spool) Enqueue(rec teledomain.ErrorRecord) bool {
	select {
	case s.queue <- rec:
		return true
	default:
		return false
	}
}

func (s *Spool) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopCh != nil {
		return
	}
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	go s.loop(s.stopCh, s.doneCh)
}

func (s *Spool) Stop(ctx context.Context) error {
	s.mu.Lock()
	stopCh := s.stopCh
	doneCh := s.doneCh
	s.stopCh = nil
	s.doneCh = nil
	s.mu.Unlock()

	if stopCh == nil {
		return nil
	}
	close(stopCh)
	select {
	case <-doneCh:
	case <-ctx.Done():
		return ctx.Err()
	}
	for len(s.queue) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := s.FlushOnce(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	return nil
}

func (s *Spool) loop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if _, err := s.FlushOnce(ctx); err != nil {
				slog.Warn("telemetry spool flush failed", "error", err)
			}
			cancel()
		}
	}
}

// FlushOnce 立即排空当前队列中至多一个批次的错误记录并落库，供后台调度与黄金测试确定性触发。
func (s *Spool) FlushOnce(ctx context.Context) (int, error) {
	batch := make([]teledomain.ErrorRecord, 0, defaultMaxBatch)
	for len(batch) < defaultMaxBatch {
		select {
		case rec := <-s.queue:
			batch = append(batch, rec)
		default:
			goto flush
		}
	}
flush:
	if len(batch) == 0 {
		return 0, nil
	}
	return s.flush.Handle(ctx, batch)
}
