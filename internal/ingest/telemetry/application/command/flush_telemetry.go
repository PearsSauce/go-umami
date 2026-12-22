package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	"umami-go/shared/common/ingest"
	"umami-go/shared/infrastructure/database"
)

// FlushTelemetry 将泳道 3 内存队列中的错误批次按 (website_id, fingerprint) 合并后在单事务内原子入库（规范 §4.3）。
type FlushTelemetry struct {
	tx    database.TransactionManager
	repo  teledomain.Repository
	sites teledomain.WebsiteLifecycleReader
}

func NewFlushTelemetry(tx database.TransactionManager, repo teledomain.Repository, sites teledomain.WebsiteLifecycleReader) *FlushTelemetry {
	return &FlushTelemetry{tx: tx, repo: repo, sites: sites}
}

func (c *FlushTelemetry) Handle(ctx context.Context, batch []teledomain.ErrorRecord) (int, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	var written int64
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		active, err := ingest.FilterBatch(txCtx, batch, c.sites.LockActiveWebsiteResets,
			func(r *teledomain.ErrorRecord) (uuid.UUID, time.Time, time.Time) {
				return r.WebsiteID, r.OccurredAt, r.ReceivedAt
			})
		if err != nil || len(active) == 0 {
			return err
		}
		written, err = c.repo.RecordErrorBatch(txCtx, active)
		return err
	}); err != nil {
		return 0, err
	}
	return int(written), nil
}
