package worker

import (
	"time"

	"umami-go/internal/ingest/vitals/application/command"
	"umami-go/internal/ingest/vitals/domain"
	"umami-go/shared/infrastructure/spool"
)

type Spool = spool.Queue[domain.VitalRecord]

func NewSpool(flush *command.FlushVitals, interval time.Duration) *Spool {
	if interval <= 0 {
		interval = 400 * time.Millisecond
	}
	return spool.New("vitals", 4096, 256, interval, flush.Handle)
}
