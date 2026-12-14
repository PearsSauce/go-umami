package command

import (
	"context"

	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	"umami-go/shared/infrastructure/database"
)

// FlushVitals 将泳道 1 扩展缓冲中的 Core Web Vitals 样本在单事务内成批入库（规范 §4.3）。
type FlushVitals struct {
	tx   database.TransactionManager
	repo vitalsdomain.Repository
}

func NewFlushVitals(tx database.TransactionManager, repo vitalsdomain.Repository) *FlushVitals {
	return &FlushVitals{tx: tx, repo: repo}
}

func (c *FlushVitals) Handle(ctx context.Context, batch []vitalsdomain.VitalRecord) (int, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		return c.repo.InsertVitalBatch(txCtx, batch)
	}); err != nil {
		return 0, err
	}
	return len(batch), nil
}
