package worker

import (
	"time"

	"umami-go/internal/workspace/link/application/command"
	"umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/spool"
)

type HitSpool = spool.Queue[domain.LinkHit]

func NewHitSpool(flush *command.FlushLinkHits, interval time.Duration) *HitSpool {
	// 直接构造的内存队列没有文件依赖。
	q, _ := OpenHitSpool(flush, interval, "", 4096)
	return q
}

func OpenHitSpool(flush *command.FlushLinkHits, interval time.Duration, dir string, capacity int) (*HitSpool, error) {
	if capacity <= 0 {
		capacity = 4096
	}
	if interval <= 0 {
		interval = 300 * time.Millisecond
	}
	return spool.Open("link_hits", capacity, 256, interval, flush.Handle, dir)
}
