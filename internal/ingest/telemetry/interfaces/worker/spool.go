package worker

import (
	"time"

	"umami-go/internal/ingest/telemetry/application/command"
	"umami-go/internal/ingest/telemetry/domain"
	"umami-go/shared/infrastructure/spool"
)

type Spool = spool.Queue[domain.ErrorRecord]

func NewSpool(flush *command.FlushTelemetry, interval time.Duration) *Spool {
	if interval <= 0 {
		interval = 400 * time.Millisecond
	}
	return spool.New("telemetry", 4096, 128, interval, flush.Handle)
}
