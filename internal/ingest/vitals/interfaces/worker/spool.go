package worker

import (
	"time"

	"umami-go/internal/ingest/vitals/application/command"
	"umami-go/internal/ingest/vitals/domain"
	"umami-go/shared/infrastructure/spool"
)

type Spool = spool.Queue[domain.VitalRecord]

func NewSpool(flush *command.FlushVitals, interval time.Duration) *Spool {
	// 直接构造的内存队列没有文件依赖。
	q, _ := OpenSpool(flush, interval, "", 4096)
	return q
}

func OpenSpool(flush *command.FlushVitals, interval time.Duration, dir string, capacity int) (*Spool, error) {
	if capacity <= 0 {
		capacity = 4096
	}
	if interval <= 0 {
		interval = 400 * time.Millisecond
	}
	return spool.Open("vitals", capacity, 256, interval, flush.Handle, dir)
}
