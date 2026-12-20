package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
)

const (
	defaultHitSpoolCap   = 4096
	defaultHitMaxBatch   = 256
	defaultHitFlushEvery = 300 * time.Millisecond
)

// HitSpool 承载短链（/q/:slug）与追踪像素（/p/:slug）命中的有界异步缓冲队列，
// 停机时由 Stop(ctx) 排空全部在队命中后再释放数据库连接池。
type HitSpool struct {
	flush    *linkcmd.FlushLinkHits
	queue    chan linkdomain.LinkHit
	interval time.Duration

	mu     sync.Mutex
	stopCh chan struct{}
	doneCh chan struct{}
}

func NewHitSpool(flush *linkcmd.FlushLinkHits, interval time.Duration) *HitSpool {
	if interval <= 0 {
		interval = defaultHitFlushEvery
	}
	return &HitSpool{
		flush:    flush,
		queue:    make(chan linkdomain.LinkHit, defaultHitSpoolCap),
		interval: interval,
	}
}

func (s *HitSpool) Enqueue(hit linkdomain.LinkHit) bool {
	select {
	case s.queue <- hit:
		return true
	default:
		return false
	}
}

func (s *HitSpool) PendingCount() int {
	return len(s.queue)
}

func (s *HitSpool) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopCh != nil {
		return
	}
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	go s.loop(s.stopCh, s.doneCh)
}

func (s *HitSpool) Stop(ctx context.Context) error {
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

func (s *HitSpool) loop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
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
				slog.Warn("link hit spool flush failed", "error", err)
			}
			cancel()
		}
	}
}

func (s *HitSpool) FlushOnce(ctx context.Context) (int, error) {
	batch := make([]linkdomain.LinkHit, 0, defaultHitMaxBatch)
	for len(batch) < defaultHitMaxBatch {
		select {
		case hit := <-s.queue:
			batch = append(batch, hit)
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
