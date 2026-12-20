package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
)

const (
	defaultSpoolCap   = 4096
	defaultMaxBatch   = 256
	defaultFlushEvery = 400 * time.Millisecond
)

// Spool 承载泳道 1 扩展 Core Web Vitals 异步有界缓冲队列，避免高频指标上报同步阻塞请求。
type Spool struct {
	flush    *vitalscmd.FlushVitals
	queue    chan vitalsdomain.VitalRecord
	interval time.Duration

	mu     sync.Mutex
	stopCh chan struct{}
	doneCh chan struct{}
}

func NewSpool(flush *vitalscmd.FlushVitals, interval time.Duration) *Spool {
	if interval <= 0 {
		interval = defaultFlushEvery
	}
	return &Spool{
		flush:    flush,
		queue:    make(chan vitalsdomain.VitalRecord, defaultSpoolCap),
		interval: interval,
	}
}

func (s *Spool) Enqueue(rec vitalsdomain.VitalRecord) bool {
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
				slog.Warn("vitals spool flush failed", "error", err)
			}
			cancel()
		}
	}
}

func (s *Spool) FlushOnce(ctx context.Context) (int, error) {
	batch := make([]vitalsdomain.VitalRecord, 0, defaultMaxBatch)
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
