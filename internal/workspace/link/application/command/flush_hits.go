package command

import (
	"context"
	"sort"

	"github.com/google/uuid"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/database"
)

// FlushLinkHits 在单条事务内对同一短链/像素聚合命中增量并批量写入留痕，
// 消除高频营销推广或邮件像素打开对 workspace_links 单行 hit_count 引发的串行行锁热点。
type FlushLinkHits struct {
	tx   database.TransactionManager
	repo linkdomain.Repository
}

func NewFlushLinkHits(tx database.TransactionManager, repo linkdomain.Repository) *FlushLinkHits {
	return &FlushLinkHits{tx: tx, repo: repo}
}

func (uc *FlushLinkHits) Handle(ctx context.Context, hits []linkdomain.LinkHit) (int, error) {
	if len(hits) == 0 {
		return 0, nil
	}

	distinctSet := make(map[uuid.UUID]struct{}, len(hits))
	distinctIDs := make([]uuid.UUID, 0, len(hits))
	for _, h := range hits {
		if _, ok := distinctSet[h.LinkID]; !ok {
			distinctSet[h.LinkID] = struct{}{}
			distinctIDs = append(distinctIDs, h.LinkID)
		}
	}

	written := 0
	if err := database.RunTx(ctx, uc.tx, func(txCtx context.Context) error {
		// 先核验仍存在的链接 ID，避免并发删链后残留的缓冲命中触发外键 23503 毒化整批写入。
		existingIDs, err := uc.repo.ListExistingLinkIDs(txCtx, distinctIDs)
		if err != nil {
			return err
		}
		if len(existingIDs) == 0 {
			return nil
		}
		alive := make(map[uuid.UUID]struct{}, len(existingIDs))
		for _, id := range existingIDs {
			alive[id] = struct{}{}
		}

		validHits := make([]linkdomain.LinkHit, 0, len(hits))
		deltas := make(map[uuid.UUID]int64, len(existingIDs))
		for _, h := range hits {
			if _, ok := alive[h.LinkID]; !ok {
				continue
			}
			validHits = append(validHits, h)
			deltas[h.LinkID]++
		}
		if len(validHits) == 0 {
			return nil
		}

		// 按 link_id 字典序固定加锁顺序，消除多实例并发批刷时的行锁死锁风险。
		orderedIDs := make([]uuid.UUID, 0, len(deltas))
		for id := range deltas {
			orderedIDs = append(orderedIDs, id)
		}
		sort.Slice(orderedIDs, func(i, j int) bool {
			return orderedIDs[i].String() < orderedIDs[j].String()
		})

		for _, id := range orderedIDs {
			if err := uc.repo.IncrementLinkHitCountBy(txCtx, id, deltas[id]); err != nil {
				return err
			}
		}
		copied, err := uc.repo.CopyLinkHits(txCtx, validHits)
		if err != nil {
			return err
		}
		written = int(copied)
		return nil
	}); err != nil {
		return 0, err
	}
	return written, nil
}
