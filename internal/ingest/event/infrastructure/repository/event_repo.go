package repository

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	eventdomain "umami-go/internal/ingest/event/domain"
	"umami-go/internal/ingest/event/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// EventRepo 实现泳道 1 批刷仓储，每个方法首行通过 inTx(ctx) 取事务守卫（规范 §4.2）。
type EventRepo struct{}

func NewEventRepo() *EventRepo {
	return &EventRepo{}
}

func inTx(ctx context.Context) (*db.Queries, database.Transaction, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, nil, err
	}
	return db.New(tx), tx, nil
}

// ResolveSessionSeqs 在批刷事务内按 (salt_period, website_id, session_id) 字典序去重排序，
// 执行两段式 1:1 规范 session_seq 解析，避免并发批刷产生死锁与重复序号。
func (r *EventRepo) ResolveSessionSeqs(ctx context.Context, keys []eventdomain.SessionSeqKey, now time.Time) (map[eventdomain.SessionSeqKey]int32, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return map[eventdomain.SessionSeqKey]int32{}, nil
	}

	sorted := deduplicateAndSortKeys(keys)
	result := make(map[eventdomain.SessionSeqKey]int32, len(sorted))

	type groupKey struct {
		saltPeriod time.Time
		websiteID  uuid.UUID
	}
	groups := make(map[groupKey][]uuid.UUID)
	var groupOrder []groupKey
	for _, k := range sorted {
		gk := groupKey{saltPeriod: k.SaltPeriod.UTC(), websiteID: k.WebsiteID}
		if _, exists := groups[gk]; !exists {
			groupOrder = append(groupOrder, gk)
		}
		groups[gk] = append(groups[gk], k.SessionID)
	}

	for _, gk := range groupOrder {
		sessionIDs := groups[gk]
		existing, err := q.LookupSessionSeqBatch(ctx, db.LookupSessionSeqBatchParams{
			SaltPeriod: gk.saltPeriod,
			WebsiteID:  gk.websiteID,
			Column3:    sessionIDs,
		})
		if err != nil {
			return nil, fmt.Errorf("lookup session_seq batch: %w", err)
		}
		found := make(map[uuid.UUID]int32, len(existing))
		for _, row := range existing {
			found[row.SessionID] = row.SessionSeq
			result[eventdomain.SessionSeqKey{
				SaltPeriod: gk.saltPeriod,
				WebsiteID:  gk.websiteID,
				SessionID:  row.SessionID,
			}] = row.SessionSeq
		}

		var missing []uuid.UUID
		for _, sid := range sessionIDs {
			if _, ok := found[sid]; !ok {
				missing = append(missing, sid)
			}
		}
		if len(missing) == 0 {
			continue
		}

		// 一次预申请连续 32 位整段，单次更新计数器行，避免逐条竞争。
		endSeq, err := q.AllocateSiteSeqBlock(ctx, db.AllocateSiteSeqBlockParams{
			WebsiteID: gk.websiteID,
			LastSeq:   int32(len(missing)),
		})
		if err != nil {
			return nil, fmt.Errorf("allocate site seq block: %w", err)
		}
		startSeq := endSeq - int32(len(missing)) + 1

		for i, sid := range missing {
			if err := q.InsertSessionSeqNoOp(ctx, db.InsertSessionSeqNoOpParams{
				SaltPeriod: gk.saltPeriod,
				WebsiteID:  gk.websiteID,
				SessionID:  sid,
				SessionSeq: startSeq + int32(i),
				CreatedAt:  now,
			}); err != nil {
				return nil, fmt.Errorf("insert session_seq noop: %w", err)
			}
		}

		// 回查最终权威序号，消除与其它并发 Flusher 撞车时的双号可能。
		resolved, err := q.LookupSessionSeqBatch(ctx, db.LookupSessionSeqBatchParams{
			SaltPeriod: gk.saltPeriod,
			WebsiteID:  gk.websiteID,
			Column3:    missing,
		})
		if err != nil {
			return nil, fmt.Errorf("re-lookup session_seq batch: %w", err)
		}
		for _, row := range resolved {
			result[eventdomain.SessionSeqKey{
				SaltPeriod: gk.saltPeriod,
				WebsiteID:  gk.websiteID,
				SessionID:  row.SessionID,
			}] = row.SessionSeq
		}
	}

	return result, nil
}

// CopyEvents 通过 pgx CopyFrom 协议在事务内批量写入核心事件表。
func (r *EventRepo) CopyEvents(ctx context.Context, events []eventdomain.NormalizedEvent) (int64, error) {
	_, tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if len(events) == 0 {
		return 0, nil
	}

	rows := make([][]any, 0, len(events))
	for _, ev := range events {
		var propsVal any
		if len(ev.Props) > 0 {
			propsVal = []byte(ev.Props)
		}
		rows = append(rows, []any{
			ev.EventID,
			ev.WebsiteID,
			ev.SessionID,
			ev.SessionSeq,
			ev.VisitID,
			ev.EventType,
			ev.URLPath,
			ev.URLQuery,
			ev.ReferrerPath,
			ev.ReferrerQuery,
			nullableString(ev.ReferrerDomain),
			ev.PageTitle,
			ev.Hostname,
			ev.Browser,
			ev.OS,
			ev.Device,
			ev.Screen,
			ev.Language,
			nullableString(ev.Country),
			nullableString(ev.UTMSource),
			nullableString(ev.UTMMedium),
			nullableString(ev.UTMCampaign),
			nullableString(ev.EventName),
			propsVal,
			ev.CreatedAt,
		})
	}

	cols := []string{
		"event_id", "website_id", "session_id", "session_seq", "visit_id",
		"event_type", "url_path", "url_query", "referrer_path", "referrer_query",
		"referrer_domain", "page_title", "hostname", "browser", "os",
		"device", "screen", "language", "country", "utm_source",
		"utm_medium", "utm_campaign", "event_name", "props", "created_at",
	}
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"ingest_website_events"}, cols, pgx.CopyFromRows(rows))
	if err != nil {
		return 0, fmt.Errorf("copy ingest_website_events: %w", err)
	}
	return n, nil
}

func (r *EventRepo) RecordBatchWatermark(ctx context.Context, websiteID uuid.UUID, count int32, minAt, maxAt time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.InsertBatchWatermark(ctx, db.InsertBatchWatermarkParams{
		WebsiteID:    websiteID,
		EventCount:   count,
		MinCreatedAt: minAt,
		MaxCreatedAt: maxAt,
	}); err != nil {
		return fmt.Errorf("insert batch watermark: %w", err)
	}
	return nil
}

func deduplicateAndSortKeys(keys []eventdomain.SessionSeqKey) []eventdomain.SessionSeqKey {
	seen := make(map[eventdomain.SessionSeqKey]struct{}, len(keys))
	out := make([]eventdomain.SessionSeqKey, 0, len(keys))
	for _, k := range keys {
		norm := eventdomain.SessionSeqKey{
			SaltPeriod: k.SaltPeriod.UTC(),
			WebsiteID:  k.WebsiteID,
			SessionID:  k.SessionID,
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].SaltPeriod.Equal(out[j].SaltPeriod) {
			return out[i].SaltPeriod.Before(out[j].SaltPeriod)
		}
		if cmp := bytes.Compare(out[i].WebsiteID[:], out[j].WebsiteID[:]); cmp != 0 {
			return cmp < 0
		}
		return bytes.Compare(out[i].SessionID[:], out[j].SessionID[:]) < 0
	})
	return out
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
