package command

import (
	"context"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	"umami-go/shared/infrastructure/database"
)

// FlushTelemetry 将泳道 3 内存队列中的错误批次按 (website_id, fingerprint) 合并后在单事务内原子入库（规范 §4.3）。
type FlushTelemetry struct {
	tx   database.TransactionManager
	repo teledomain.Repository
}

func NewFlushTelemetry(tx database.TransactionManager, repo teledomain.Repository) *FlushTelemetry {
	return &FlushTelemetry{tx: tx, repo: repo}
}

func (c *FlushTelemetry) Handle(ctx context.Context, batch []teledomain.ErrorRecord) (int, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	var written int64
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		var err error
		written, err = c.repo.RecordErrorBatch(txCtx, batch)
		return err
	}); err != nil {
		return 0, err
	}
	return int(written), nil
}
