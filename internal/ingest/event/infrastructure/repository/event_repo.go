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

// EventRepo 实现泳道 1 批刷与安全水位交接仓储，每个方法首行通过 inTx(ctx) 取事务守卫（规范 §4.2）。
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

// CopyEvents 通过 pgx CopyFrom 协议在事务内批量写入核心事件表，并打上权威 batch_id 归属。
func (r *EventRepo) CopyEvents(ctx context.Context, events []eventdomain.NormalizedEvent, batchIDs map[uuid.UUID]int64) (int64, error) {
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
			nullableString(ev.Region),
			nullableString(ev.City),
			ev.Latitude,
			ev.Longitude,
			nullableString(ev.UTMSource),
			nullableString(ev.UTMMedium),
			nullableString(ev.UTMCampaign),
			nullableString(ev.EventName),
			propsVal,
			ev.CreatedAt,
			batchIDs[ev.WebsiteID],
		})
	}

	cols := []string{
		"event_id", "website_id", "session_id", "session_seq", "visit_id",
		"event_type", "url_path", "url_query", "referrer_path", "referrer_query",
		"referrer_domain", "page_title", "hostname", "browser", "os",
		"device", "screen", "language", "country", "region", "city", "latitude", "longitude", "utm_source",
		"utm_medium", "utm_campaign", "event_name", "props", "created_at", "batch_id",
	}
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"ingest_website_events"}, cols, pgx.CopyFromRows(rows))
	if err != nil {
		return 0, fmt.Errorf("copy ingest_website_events: %w", err)
	}
	return n, nil
}

func (r *EventRepo) RecordBatchWatermark(ctx context.Context, websiteID uuid.UUID, count int32, minAt, maxAt time.Time) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	batchID, err := q.InsertBatchWatermark(ctx, db.InsertBatchWatermarkParams{
		WebsiteID:    websiteID,
		EventCount:   count,
		MinCreatedAt: minAt,
		MaxCreatedAt: maxAt,
	})
	if err != nil {
		return 0, fmt.Errorf("insert batch watermark: %w", err)
	}
	return batchID, nil
}

func (r *EventRepo) ClaimSafeWatermarks(ctx context.Context, limit int32) ([]eventdomain.SafeWatermark, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ClaimSafeWatermarks(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("claim safe watermarks: %w", err)
	}
	out := make([]eventdomain.SafeWatermark, 0, len(rows))
	for _, row := range rows {
		out = append(out, eventdomain.SafeWatermark{
			BatchID:      row.BatchID,
			WebsiteID:    row.WebsiteID,
			EventCount:   row.EventCount,
			MinCreatedAt: row.MinCreatedAt,
			MaxCreatedAt: row.MaxCreatedAt,
		})
	}
	return out, nil
}

func (r *EventRepo) ListEventsByBatchIDs(ctx context.Context, websiteID uuid.UUID, batchIDs []int64) ([]eventdomain.RollupSourceEvent, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListEventsByBatchIDs(ctx, db.ListEventsByBatchIDsParams{
		WebsiteID: websiteID,
		Column2:   batchIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("list events by batch ids: %w", err)
	}
	out := make([]eventdomain.RollupSourceEvent, 0, len(rows))
	for _, row := range rows {
		out = append(out, eventdomain.RollupSourceEvent{
			EventID:        row.EventID,
			WebsiteID:      row.WebsiteID,
			SessionSeq:     row.SessionSeq,
			VisitID:        row.VisitID,
			EventType:      row.EventType,
			URLPath:        row.UrlPath,
			ReferrerDomain: row.ReferrerDomain.String,
			Country:        row.Country.String,
			Region:         row.Region.String,
			City:           row.City.String,
			Browser:        row.Browser,
			OS:             row.Os,
			Device:         row.Device,
			UTMSource:      row.UtmSource.String,
			EventName:      row.EventName.String,
			CreatedAt:      row.CreatedAt,
		})
	}
	return out, nil
}

func (r *EventRepo) MarkWatermarksProcessed(ctx context.Context, batchIDs []int64) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.MarkWatermarksProcessed(ctx, batchIDs); err != nil {
		return fmt.Errorf("mark watermarks processed: %w", err)
	}
	return nil
}

// PurgeWebsiteEvents 在事务内清空指定站点的泳道 1 事件、水位与会话序号映射。
func (r *EventRepo) PurgeWebsiteEvents(ctx context.Context, websiteID uuid.UUID) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	var total int64
	if n, err := q.DeleteWebsiteEventsBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete website events by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteBatchWatermarksBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete batch watermarks by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteSessionSeqBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete session seq by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteSiteSeqCounterBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete site seq counter by site: %w", err)
	} else {
		total += n
	}
	return total, nil
}

// PurgeExpiredEvents 按批清理早于 cutoff 的过期事件、已汇总水位与旧会话序号映射。
func (r *EventRepo) PurgeExpiredEvents(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if batchLimit <= 0 {
		batchLimit = 5000
	}
	utcCutoff := cutoff.UTC()
	var total int64
	for {
		n, err := q.DeleteExpiredWebsiteEventsBatch(ctx, db.DeleteExpiredWebsiteEventsBatchParams{
			CreatedAt: utcCutoff,
			Limit:     batchLimit,
		})
		if err != nil {
			return total, fmt.Errorf("delete expired website events batch: %w", err)
		}
		total += n
		if n < int64(batchLimit) {
			break
		}
	}
	if n, err := q.DeleteExpiredBatchWatermarks(ctx, utcCutoff); err != nil {
		return total, fmt.Errorf("delete expired batch watermarks: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteExpiredSessionSeq(ctx, utcCutoff); err != nil {
		return total, fmt.Errorf("delete expired session seq: %w", err)
	} else {
		total += n
	}
	return total, nil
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
