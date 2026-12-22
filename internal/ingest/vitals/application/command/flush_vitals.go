package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	"umami-go/shared/common/ingest"
	"umami-go/shared/infrastructure/database"
)

// FlushVitals 将泳道 1 扩展缓冲中的 Core Web Vitals 样本在单事务内成批入库（规范 §4.3）。
type FlushVitals struct {
	tx    database.TransactionManager
	repo  vitalsdomain.Repository
	sites vitalsdomain.WebsiteLifecycleReader
}

func NewFlushVitals(tx database.TransactionManager, repo vitalsdomain.Repository, sites vitalsdomain.WebsiteLifecycleReader) *FlushVitals {
	return &FlushVitals{tx: tx, repo: repo, sites: sites}
}

func (c *FlushVitals) Handle(ctx context.Context, batch []vitalsdomain.VitalRecord) (int, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	var written int64
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		active, err := ingest.FilterBatch(txCtx, batch, c.sites.LockActiveWebsiteResets,
			func(r *vitalsdomain.VitalRecord) (uuid.UUID, time.Time, time.Time) {
				return r.WebsiteID, r.CreatedAt, r.ReceivedAt
			})
		if err != nil || len(active) == 0 {
			return err
		}
		written, err = c.repo.InsertVitalBatch(txCtx, active)
		return err
	}); err != nil {
		return 0, err
	}
	return int(written), nil
}
