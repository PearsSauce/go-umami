// Package ingest 保存各采集通道共用的批次生命周期判据。
package ingest

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// FilterBatch 在批刷事务中按站点去重，只请求一次带锁的重置水位。
// 旧 WAL 缺少接收时间时仍按事件时间过滤。新记录须同时检查两种时间，
// 防止客户端时钟偏快导致重置前已入队的记录在重置后重新落库。
func FilterBatch[T any](ctx context.Context, batch []T,
	lock func(context.Context, []uuid.UUID) (map[uuid.UUID]time.Time, error),
	fields func(*T) (site uuid.UUID, occurredAt, receivedAt time.Time),
) ([]T, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	seen := make(map[uuid.UUID]struct{})
	ids := make([]uuid.UUID, 0)
	for i := range batch {
		id, _, _ := fields(&batch[i])
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	resets, err := lock(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock website lifecycles: %w", err)
	}
	// 原始队列在事务回滚后要按原顺序重试，只有出现被过滤记录时才复制。
	var kept []T
	for i := range batch {
		id, occurred, received := fields(&batch[i])
		reset, active := resets[id]
		if !active || occurred.Before(reset) || (!received.IsZero() && received.Before(reset)) {
			if kept == nil {
				kept = make([]T, i, len(batch))
				copy(kept, batch[:i])
			}
			continue
		}
		if kept != nil {
			kept = append(kept, batch[i])
		}
	}
	if kept == nil {
		return batch, nil
	}
	return kept, nil
}
