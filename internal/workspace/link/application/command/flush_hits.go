package command

import (
	"context"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/database"
)

// FlushLinkHits 在同一事务内记录短链与像素命中，避免重试时重复累计。
type FlushLinkHits struct {
	tx   database.TransactionManager
	repo linkdomain.Repository
}

func NewFlushLinkHits(tx database.TransactionManager, repo linkdomain.Repository) *FlushLinkHits {
	return &FlushLinkHits{tx: tx, repo: repo}
}

func (c *FlushLinkHits) Handle(ctx context.Context, hits []linkdomain.LinkHit) (int, error) {
	if len(hits) == 0 {
		return 0, nil
	}
	var written int64
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		var err error
		written, err = c.repo.RecordLinkHits(txCtx, hits)
		return err
	}); err != nil {
		return 0, err
	}
	return int(written), nil
}
