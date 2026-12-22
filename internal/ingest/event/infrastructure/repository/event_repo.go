package repository

import (
	"bytes"
	"context"
	"errors"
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

		seqVals := make([]int32, len(missing))
		for i := range missing {
			seqVals[i] = startSeq + int32(i)
		}
		if err := q.InsertSessionSeqBatchNoOp(ctx, db.InsertSessionSeqBatchNoOpParams{
			Column1: gk.saltPeriod,
			Column2: gk.websiteID,
			Column3: missing,
			Column4: seqVals,
			Column5: now,
		}); err != nil {
			return nil, fmt.Errorf("insert session_seq batch noop: %w", err)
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

// CopyEvents 通过事务级暂存表执行高速 pgx CopyFrom 并以 ON CONFLICT DO NOTHING 幂等合入核心事件表，
// 返回总净新增行数与每站真实净新增统计，防止本地 WAL 重启重放已提交事件时因主键冲突阻塞泳道 1。
func (r *EventRepo) CopyEvents(ctx context.Context, events []eventdomain.NormalizedEvent, batchIDs map[uuid.UUID]int64) (int64, map[uuid.UUID]eventdomain.SiteBatchInsertStats, error) {
	_, tx, err := inTx(ctx)
	if err != nil {
		return 0, nil, err
	}
	if len(events) == 0 {
		return 0, map[uuid.UUID]eventdomain.SiteBatchInsertStats{}, nil
	}

	if _, err := tx.Exec(ctx, `
		CREATE TEMP TABLE IF NOT EXISTS _stage_ingest_website_events (
			LIKE ingest_website_events
		) ON COMMIT DROP
	`); err != nil {
		return 0, nil, fmt.Errorf("create stage ingest_website_events: %w", err)
	}
	if _, err := tx.Exec(ctx, `TRUNCATE _stage_ingest_website_events`); err != nil {
		return 0, nil, fmt.Errorf("truncate stage ingest_website_events: %w", err)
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
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"_stage_ingest_website_events"}, cols, pgx.CopyFromRows(rows)); err != nil {
		return 0, nil, fmt.Errorf("copy stage ingest_website_events: %w", err)
	}

	insertedRows, err := tx.Query(ctx, `
		INSERT INTO ingest_website_events (
			event_id, website_id, session_id, session_seq, visit_id,
			event_type, url_path, url_query, referrer_path, referrer_query,
			referrer_domain, page_title, hostname, browser, os,
			device, screen, language, country, region, city, latitude, longitude, utm_source,
			utm_medium, utm_campaign, event_name, props, created_at, batch_id
		)
		SELECT
			event_id, website_id, session_id, session_seq, visit_id,
			event_type, url_path, url_query, referrer_path, referrer_query,
			referrer_domain, page_title, hostname, browser, os,
			device, screen, language, country, region, city, latitude, longitude, utm_source,
			utm_medium, utm_campaign, event_name, props, created_at, batch_id
		FROM _stage_ingest_website_events
		ON CONFLICT (website_id, created_at, event_id) DO NOTHING
		RETURNING website_id, created_at
	`)
	if err != nil {
		return 0, nil, fmt.Errorf("merge ingest_website_events: %w", err)
	}
	defer insertedRows.Close()

	var totalInserted int64
	statsBySite := make(map[uuid.UUID]eventdomain.SiteBatchInsertStats, len(batchIDs))
	for insertedRows.Next() {
		var siteID uuid.UUID
		var createdAt time.Time
		if err := insertedRows.Scan(&siteID, &createdAt); err != nil {
			return 0, nil, fmt.Errorf("scan inserted ingest_website_events: %w", err)
		}
		totalInserted++
		st, exists := statsBySite[siteID]
		if !exists {
			statsBySite[siteID] = eventdomain.SiteBatchInsertStats{
				InsertedCount: 1,
				MinCreatedAt:  createdAt,
				MaxCreatedAt:  createdAt,
			}
		} else {
			st.InsertedCount++
			if createdAt.Before(st.MinCreatedAt) {
				st.MinCreatedAt = createdAt
			}
			if createdAt.After(st.MaxCreatedAt) {
				st.MaxCreatedAt = createdAt
			}
			statsBySite[siteID] = st
		}
	}
	if err := insertedRows.Err(); err != nil {
		return 0, nil, fmt.Errorf("iterate inserted ingest_website_events: %w", err)
	}
	return totalInserted, statsBySite, nil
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

func (r *EventRepo) UpdateBatchWatermarkStats(ctx context.Context, batchID int64, count int32, minAt, maxAt time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpdateBatchWatermarkStats(ctx, db.UpdateBatchWatermarkStatsParams{
		BatchID:      batchID,
		EventCount:   count,
		MinCreatedAt: minAt,
		MaxCreatedAt: maxAt,
	}); err != nil {
		return fmt.Errorf("update batch watermark stats: %w", err)
	}
	return nil
}

func (r *EventRepo) DeleteBatchWatermarkByID(ctx context.Context, batchID int64) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.DeleteBatchWatermarkByID(ctx, batchID); err != nil {
		return fmt.Errorf("delete batch watermark by id: %w", err)
	}
	return nil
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
	if err := q.DeleteEventCoverageBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("reset event coverage: %w", err)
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

// GetMinUnprocessedWatermarkCreatedAt 查询尚未进入位图汇总的最早批次时间，用于阻断清理未汇总事件。
func (r *EventRepo) GetMinUnprocessedWatermarkCreatedAt(ctx context.Context) (*time.Time, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	ts, err := q.GetMinUnprocessedWatermarkCreatedAt(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get min unprocessed watermark: %w", err)
	}
	u := ts.UTC()
	return &u, nil
}

// PurgeExpiredWebsiteEventsBatch 在单次短事务内按批次上限清理早于 cutoff 的过期原始事件；
// 启用 TimescaleDB 超表时先以 drop_chunks 整块回收完整过期分片，再对边界分片做限量行级删除。
func (r *EventRepo) PurgeExpiredWebsiteEventsBatch(ctx context.Context, cutoff time.Time, batchLimit int32) (int64, error) {
	q, tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return 0, err
	}
	end, err := database.ExpiredChunkEnd(ctx, tx, "ingest_website_events", cutoff)
	if err != nil {
		return 0, fmt.Errorf("inspect expired event chunks: %w", err)
	}
	var deleted int64
	if end != nil {
		// 新事件在写明细前先登记水位。锁定登记窗口并复查最早待处理批次，
		// 防止 GC 预检后新增的迟到事件随整个分片一起消失。
		if _, err := tx.Exec(ctx, "LOCK TABLE ingest_batch_watermark IN SHARE MODE"); err != nil {
			return 0, err
		}
		first, err := r.GetMinUnprocessedWatermarkCreatedAt(ctx)
		if err != nil {
			return 0, err
		}
		if first == nil || !first.Before(*end) {
			deleted, err = q.MarkExpiredChunkCoverage(ctx, db.MarkExpiredChunkCoverageParams{ChunkEnd: *end, Cutoff: cutoff.UTC()})
			if err != nil {
				return 0, err
			}
			dropped, err := database.DropHypertableChunks(ctx, tx, "ingest_website_events", *end)
			if err != nil {
				return 0, fmt.Errorf("drop expired website event chunks: %w", err)
			}
			if dropped == 0 {
				return 0, errors.New("expired event chunks changed during cleanup")
			}
		}
	}
	if batchLimit <= 0 {
		batchLimit = 5000
	}
	rows, err := q.DeleteExpiredWebsiteEventsBatch(ctx, db.DeleteExpiredWebsiteEventsBatchParams{
		CreatedAt: cutoff.UTC(),
		Limit:     batchLimit,
	})
	if err != nil {
		return 0, fmt.Errorf("delete expired website events batch: %w", err)
	}
	if len(rows) == 0 {
		return deleted, nil
	}
	ids := make([]uuid.UUID, len(rows))
	times := make([]time.Time, len(rows))
	for i, row := range rows {
		ids[i], times[i] = row.WebsiteID, row.LastDeleted
		deleted += row.Deleted
	}
	if err := q.AdvanceEventCoverage(ctx, db.AdvanceEventCoverageParams{
		Column1: ids, Column2: times, Column3: cutoff.UTC(),
	}); err != nil {
		return 0, fmt.Errorf("advance event coverage: %w", err)
	}
	return deleted, nil
}

// PurgeExpiredWatermarksAndSessionSeq 清理已汇总的旧批次水位与过期月盐会话映射，严禁触碰 ingest_site_seq_counter。
func (r *EventRepo) PurgeExpiredWatermarksAndSessionSeq(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (int64, int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, 0, err
	}
	wmDeleted, err := q.DeleteExpiredBatchWatermarks(ctx, detailCutoff.UTC())
	if err != nil {
		return 0, 0, fmt.Errorf("delete expired batch watermarks: %w", err)
	}
	seqDeleted, err := q.DeleteExpiredSessionSeq(ctx, sessionSaltCutoff.UTC())
	if err != nil {
		return wmDeleted, 0, fmt.Errorf("delete expired session seq: %w", err)
	}
	return wmDeleted, seqDeleted, nil
}

// PreviewExpiredEvents 在只读事务内预估过期原始事件与过期月盐会话映射的待清理行数。
func (r *EventRepo) PreviewExpiredEvents(ctx context.Context, detailCutoff, sessionSaltCutoff time.Time) (int64, int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, 0, err
	}
	evCount, err := q.CountExpiredWebsiteEvents(ctx, detailCutoff.UTC())
	if err != nil {
		return 0, 0, fmt.Errorf("count expired website events: %w", err)
	}
	seqCount, err := q.CountExpiredSessionSeq(ctx, sessionSaltCutoff.UTC())
	if err != nil {
		return evCount, 0, fmt.Errorf("count expired session seq: %w", err)
	}
	return evCount, seqCount, nil
}

// ComputeDailyVisitStatsForWindow 计算指定站点在半开区间 [startUTC, endUTC) 内的精确访问次数、跳出次数与总停留秒数，
// 供清理过期明细前无损回填历史日汇总行。
func (r *EventRepo) ComputeDailyVisitStatsForWindow(ctx context.Context, websiteID uuid.UUID, startUTC, endUTC time.Time) (int64, int64, int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	row, err := q.ComputeDailyVisitStatsForWindow(ctx, db.ComputeDailyVisitStatsForWindowParams{
		WebsiteID:   websiteID,
		CreatedAt:   startUTC.UTC(),
		CreatedAt_2: endUTC.UTC(),
	})
	if err != nil {
		return 0, 0, 0, fmt.Errorf("compute daily visit stats for window: %w", err)
	}
	return row.Visits, row.Bounces, row.TotalDurationSec, nil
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
