package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	recordingcmd "umami-go/internal/ingest/recording/application/command"
	recordingdomain "umami-go/internal/ingest/recording/domain"
)

const (
	maxQueuedReplays   = 256
	maxQueuedClicks    = 4096
	maxQueuedSnapshots = 64
)

// Spool 为泳道 2（/api/record）提供异步内存缓冲与后台定时落盘器，
// 保证采集入口不执行同步数据库事务与对象存储 I/O（规范 §4.3）。
type Spool struct {
	flusher  *recordingcmd.FlushRecording
	interval time.Duration

	mu        sync.Mutex
	replays   []recordingdomain.ReplayEnvelope
	clicks    []recordingdomain.HeatmapClick
	snapshots []recordingdomain.HeatmapSnapshotEnvelope

	cancel context.CancelFunc
	done   chan struct{}
}

func NewSpool(flusher *recordingcmd.FlushRecording, interval time.Duration) *Spool {
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	return &Spool{
		flusher:  flusher,
		interval: interval,
	}
}

func (s *Spool) EnqueueReplay(item recordingdomain.ReplayEnvelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.replays) >= maxQueuedReplays {
		return recordingdomain.ErrQueueFull
	}
	s.replays = append(s.replays, item)
	return nil
}

func (s *Spool) EnqueueClicks(items []recordingdomain.HeatmapClick) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.clicks)+len(items) > maxQueuedClicks {
		return recordingdomain.ErrQueueFull
	}
	s.clicks = append(s.clicks, items...)
	return nil
}

func (s *Spool) EnqueueSnapshot(item recordingdomain.HeatmapSnapshotEnvelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.snapshots) >= maxQueuedSnapshots {
		return recordingdomain.ErrQueueFull
	}
	s.snapshots = append(s.snapshots, item)
	return nil
}

// Start 启动后台定时落盘协程。
func (s *Spool) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.FlushOnce(ctx); err != nil {
					slog.Error("lane2 recording spool flush failed", "error", err)
				}
			}
		}
	}()
}

// Stop 停机前执行最后一次排空落盘，防止优雅停机丢失内存队列数据。
func (s *Spool) Stop(ctx context.Context) {
	if s.cancel != nil {
		s.cancel()
	}
	if s.done != nil {
		<-s.done
	}
	if _, err := s.FlushOnce(ctx); err != nil {
		slog.Error("lane2 final flush failed", "error", err)
	}
}

// FlushOnce 原子摘取当前待落盘批次并按 BlobStore -> RunTx 顺序完成落库。
func (s *Spool) FlushOnce(ctx context.Context) (int, error) {
	s.mu.Lock()
	replays := s.replays
	s.replays = nil
	clicks := s.clicks
	s.clicks = nil
	snaps := s.snapshots
	s.snapshots = nil
	s.mu.Unlock()

	total := 0
	if len(replays) > 0 {
		n, err := s.flusher.HandleReplayBatch(ctx, replays)
		total += n
		if err != nil {
			return total, err
		}
	}
	if len(clicks) > 0 {
		n, err := s.flusher.HandleHeatmapClicks(ctx, clicks)
		total += n
		if err != nil {
			return total, err
		}
	}
	if len(snaps) > 0 {
		n, err := s.flusher.HandleHeatmapSnapshots(ctx, snaps)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
