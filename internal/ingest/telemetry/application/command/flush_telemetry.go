package command

import (
	"context"
	"sort"

	"github.com/google/uuid"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	"umami-go/shared/common/idgen"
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

type issueBucketKey struct {
	websiteID   uuid.UUID
	fingerprint string
}

type issueBucket struct {
	key     issueBucketKey
	records []teledomain.ErrorRecord
}

func (c *FlushTelemetry) Handle(ctx context.Context, batch []teledomain.ErrorRecord) (int, error) {
	if len(batch) == 0 {
		return 0, nil
	}

	grouped := make(map[issueBucketKey]*issueBucket, len(batch))
	keys := make([]issueBucketKey, 0, len(batch))
	for _, rec := range batch {
		k := issueBucketKey{websiteID: rec.WebsiteID, fingerprint: rec.Fingerprint}
		b, ok := grouped[k]
		if !ok {
			b = &issueBucket{key: k}
			grouped[k] = b
			keys = append(keys, k)
		}
		b.records = append(b.records, rec)
	}

	// 按确定顺序排序上锁，消除并发批刷时的行锁交叉死锁风险。
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].websiteID != keys[j].websiteID {
			return keys[i].websiteID.String() < keys[j].websiteID.String()
		}
		return keys[i].fingerprint < keys[j].fingerprint
	})

	flushed := 0
	err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		eventItems := make([]teledomain.ErrorEventBatchItem, 0, len(batch))
		for _, k := range keys {
			b := grouped[k]
			first := b.records[0]
			firstSeen := first.OccurredAt
			lastSeen := first.OccurredAt
			lastURL := first.URLPath
			lastRelease := first.Release

			for _, rec := range b.records[1:] {
				if rec.OccurredAt.Before(firstSeen) {
					firstSeen = rec.OccurredAt
				}
				if !rec.OccurredAt.Before(lastSeen) {
					lastSeen = rec.OccurredAt
					lastURL = rec.URLPath
					if rec.Release != "" {
						lastRelease = rec.Release
					}
				}
			}

			issue, err := c.repo.UpsertErrorIssue(txCtx, teledomain.UpsertIssueInput{
				ID:              idgen.MustNewV7(),
				WebsiteID:       first.WebsiteID,
				Fingerprint:     first.Fingerprint,
				Name:            first.Name,
				Message:         first.Message,
				NormalizedStack: first.NormalizedStack,
				Occurrences:     int64(len(b.records)),
				FirstSeenAt:     firstSeen,
				LastSeenAt:      lastSeen,
				LastURLPath:     lastURL,
				LastRelease:     lastRelease,
			})
			if err != nil {
				return err
			}
			for _, rec := range b.records {
				eventItems = append(eventItems, teledomain.ErrorEventBatchItem{
					IssueID: issue.ID,
					Record:  rec,
				})
			}
		}
		copied, err := c.repo.CopyErrorEvents(txCtx, eventItems)
		if err != nil {
			return err
		}
		flushed = int(copied)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return flushed, nil
}
