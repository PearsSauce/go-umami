package worker

import (
	"time"

	"umami-go/internal/workspace/link/application/command"
	"umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/spool"
)

type HitSpool = spool.Queue[domain.LinkHit]

func NewHitSpool(flush *command.FlushLinkHits, interval time.Duration) *HitSpool {
	if interval <= 0 {
		interval = 300 * time.Millisecond
	}
	return spool.New("link_hits", 4096, 256, interval, flush.Handle)
}
