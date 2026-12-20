package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	rollupdomain "umami-go/internal/analytics/rollup/domain"
	"umami-go/internal/analytics/rollup/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// RollupRepo 实现全时区精确位图、永久总计基线与访问摘要仓储；每个方法首行必须通过 inTx(ctx) 取事务守卫（规范 §4.2）。
type RollupRepo struct{}

func NewRollupRepo() *RollupRepo {
	return &RollupRepo{}
}

func inTx(ctx context.Context) (*db.Queries, database.Transaction, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, nil, err
	}
	return db.New(tx), tx, nil
}

// PrepareRollupTx 在单批推进事务内设置 lock_timeout=2s 并抢占事务级 advisory lock，
// 事务提交或回滚时锁自动释放，杜绝连接池跨请求泄漏锁（规范 §8.4）。
func (r *RollupRepo) PrepareRollupTx(ctx context.Context) (bool, error) {
	_, tx, err := inTx(ctx)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return false, fmt.Errorf("set rollup lock_timeout: %w", err)
	}
	var locked bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtext('umami.analytics.rollup'))").Scan(&locked); err != nil {
		return false, fmt.Errorf("acquire rollup advisory xact lock: %w", err)
	}
	return locked, nil
}

func (r *RollupRepo) MergeSiteTZDaily(ctx context.Context, websiteID uuid.UUID, deltas []rollupdomain.SiteTZDailyDelta, now time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if len(deltas) == 0 {
		return nil
	}

	sort.Slice(deltas, func(i, j int) bool { return deltas[i].LocalDay.Before(deltas[j].LocalDay) })
	days := make([]time.Time, len(deltas))
	for i, d := range deltas {
		days[i] = d.LocalDay
	}

	existingRows, err := q.ListSiteTZDailyForUpdate(ctx, db.ListSiteTZDailyForUpdateParams{
		WebsiteID: websiteID,
		Column2:   days,
	})
	if err != nil {
		return fmt.Errorf("select site_tz_uv_daily for update: %w", err)
	}
	existing := make(map[string]db.ListSiteTZDailyForUpdateRow, len(existingRows))
	for _, row := range existingRows {
		existing[row.LocalDay.Format("2006-01-02")] = row
	}

	for _, d := range deltas {
		merged := d.Bitmap.Clone()
		pv := d.Pageviews
		ev := d.Events
		visits := d.Visits
		bounces := d.Bounces
		durSec := d.TotalDurationSec
		if prev, ok := existing[d.LocalDay.Format("2006-01-02")]; ok {
			prevBM, decErr := decodeBitmap(prev.UvBm)
			if decErr != nil {
				return decErr
			}
			merged.Or(prevBM)
			pv += prev.Pageviews
			ev += prev.Events
			visits += prev.Visits
			bounces += prev.Bounces
			durSec += prev.TotalDurationSec
		}
		if visits < 0 {
			visits = 0
		}
		if bounces < 0 {
			bounces = 0
		}
		if durSec < 0 {
			durSec = 0
		}
		raw, encErr := encodeBitmap(merged)
		if encErr != nil {
			return encErr
		}
		if err := q.UpsertSiteTZDaily(ctx, db.UpsertSiteTZDailyParams{
			WebsiteID:        websiteID,
			ReportTimezone:   d.ReportTimezone,
			LocalDay:         d.LocalDay,
			UvBm:             raw,
			Pageviews:        pv,
			Events:           ev,
			Visits:           visits,
			Bounces:          bounces,
			TotalDurationSec: durSec,
			UpdatedAt:        now,
		}); err != nil {
			return fmt.Errorf("upsert site_tz_uv_daily: %w", err)
		}
	}
	return nil
}

func (r *RollupRepo) MergeUTCHourly(ctx context.Context, websiteID uuid.UUID, deltas []rollupdomain.UTCHourlyDelta, now time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if len(deltas) == 0 {
		return nil
	}

	sort.Slice(deltas, func(i, j int) bool { return deltas[i].UTCHour.Before(deltas[j].UTCHour) })
	hours := make([]time.Time, len(deltas))
	for i, d := range deltas {
		hours[i] = d.UTCHour
	}

	existingRows, err := q.ListUTCHourlyForUpdate(ctx, db.ListUTCHourlyForUpdateParams{
		WebsiteID: websiteID,
		Column2:   hours,
	})
	if err != nil {
		return fmt.Errorf("select cagg_uv_hourly for update: %w", err)
	}
	existing := make(map[int64]db.ListUTCHourlyForUpdateRow, len(existingRows))
	for _, row := range existingRows {
		existing[row.UtcHour.UTC().Unix()] = row
	}

	for _, d := range deltas {
		merged := d.Bitmap.Clone()
		pv := d.Pageviews
		ev := d.Events
		if prev, ok := existing[d.UTCHour.UTC().Unix()]; ok {
			prevBM, decErr := decodeBitmap(prev.UvBm)
			if decErr != nil {
				return decErr
			}
			merged.Or(prevBM)
			pv += prev.Pageviews
			ev += prev.Events
		}
		raw, encErr := encodeBitmap(merged)
		if encErr != nil {
			return encErr
		}
		if err := q.UpsertUTCHourly(ctx, db.UpsertUTCHourlyParams{
			WebsiteID: websiteID,
			UtcHour:   d.UTCHour.UTC(),
			UvBm:      raw,
			Pageviews: pv,
			Events:    ev,
			UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("upsert cagg_uv_hourly: %w", err)
		}
	}
	return nil
}

func (r *RollupRepo) MergeDimHourly(ctx context.Context, websiteID uuid.UUID, deltas []rollupdomain.DimHourlyDelta) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	if len(deltas) == 0 {
		return nil
	}

	sort.Slice(deltas, func(i, j int) bool {
		if !deltas[i].Key.UTCHour.Equal(deltas[j].Key.UTCHour) {
			return deltas[i].Key.UTCHour.Before(deltas[j].Key.UTCHour)
		}
		if deltas[i].Key.DimType != deltas[j].Key.DimType {
			return deltas[i].Key.DimType < deltas[j].Key.DimType
		}
		return deltas[i].Key.DimValue < deltas[j].Key.DimValue
	})

	for _, d := range deltas {
		merged := d.Bitmap.Clone()
		pv := d.Pageviews
		ev := d.Events
		prev, err := q.GetDimHourlyForUpdate(ctx, db.GetDimHourlyForUpdateParams{
			WebsiteID: websiteID,
			UtcHour:   d.Key.UTCHour.UTC(),
			DimType:   d.Key.DimType,
			DimValue:  d.Key.DimValue,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("select dim_uv_hourly for update: %w", err)
		}
		if err == nil {
			prevBM, decErr := decodeBitmap(prev.UvBm)
			if decErr != nil {
				return decErr
			}
			merged.Or(prevBM)
			pv += prev.Pageviews
			ev += prev.Events
		}
		raw, encErr := encodeBitmap(merged)
		if encErr != nil {
			return encErr
		}
		if err := q.UpsertDimHourly(ctx, db.UpsertDimHourlyParams{
			WebsiteID: websiteID,
			UtcHour:   d.Key.UTCHour.UTC(),
			DimType:   d.Key.DimType,
			DimValue:  d.Key.DimValue,
			UvBm:      raw,
			Pageviews: pv,
			Events:    ev,
		}); err != nil {
			return fmt.Errorf("upsert dim_uv_hourly: %w", err)
		}
	}
	return nil
}

// UpsertVisitSummaries 在事务内先按主键锁读取既有访次状态，再写入最新状态并返回按自然日汇总的精确访次差分。
func (r *RollupRepo) UpsertVisitSummaries(ctx context.Context, websiteID uuid.UUID, deltas []rollupdomain.VisitDelta) (map[string]rollupdomain.DailyVisitStatsDelta, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	dailyDeltas := make(map[string]rollupdomain.DailyVisitStatsDelta)
	if len(deltas) == 0 {
		return dailyDeltas, nil
	}

	sort.Slice(deltas, func(i, j int) bool {
		if !deltas[i].StartedAt.Equal(deltas[j].StartedAt) {
			return deltas[i].StartedAt.Before(deltas[j].StartedAt)
		}
		return bytes.Compare(deltas[i].VisitID[:], deltas[j].VisitID[:]) < 0
	})

	minStarted := deltas[0].StartedAt
	maxStarted := deltas[0].StartedAt
	visitIDs := make([]uuid.UUID, len(deltas))
	for i, v := range deltas {
		visitIDs[i] = v.VisitID
		if v.StartedAt.Before(minStarted) {
			minStarted = v.StartedAt
		}
		if v.StartedAt.After(maxStarted) {
			maxStarted = v.StartedAt
		}
	}

	existingRows, err := q.ListVisitSummariesForUpdate(ctx, db.ListVisitSummariesForUpdateParams{
		WebsiteID:   websiteID,
		StartedAt:   minStarted,
		StartedAt_2: maxStarted,
		Column4:     visitIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("select visit_summary for update: %w", err)
	}
	type visitKey struct {
		startedUnix int64
		visitID     uuid.UUID
	}
	existing := make(map[visitKey]rollupdomain.VisitState, len(existingRows))
	for _, row := range existingRows {
		existing[visitKey{startedUnix: row.StartedAt.UTC().Unix(), visitID: row.VisitID}] = rollupdomain.VisitState{
			FirstEventAt: row.FirstEventAt.UTC(),
			EndedAt:      row.EndedAt.UTC(),
			Pageviews:    row.Pageviews,
		}
	}

	for _, v := range deltas {
		k := visitKey{startedUnix: v.StartedAt.UTC().Unix(), visitID: v.VisitID}
		var prevPtr *rollupdomain.VisitState
		if st, ok := existing[k]; ok {
			prevCopy := st
			prevPtr = &prevCopy
		}
		diff := rollupdomain.ComputeVisitTransitionDelta(prevPtr, v)
		if !v.LocalDay.IsZero() {
			dayKey := v.LocalDay.Format("2006-01-02")
			acc := dailyDeltas[dayKey]
			acc.Visits += diff.Visits
			acc.Bounces += diff.Bounces
			acc.TotalDurationSec += diff.TotalDurationSec
			dailyDeltas[dayKey] = acc
		}

		firstAt := v.FirstEventAt
		if firstAt.IsZero() {
			firstAt = v.EndedAt
		}
		if err := q.UpsertVisitSummary(ctx, db.UpsertVisitSummaryParams{
			WebsiteID:    v.WebsiteID,
			StartedAt:    v.StartedAt,
			VisitID:      v.VisitID,
			SessionSeq:   v.SessionSeq,
			FirstEventAt: firstAt,
			EndedAt:      v.EndedAt,
			Pageviews:    v.Pageviews,
			EntryPath:    v.EntryPath,
			ExitPath:     v.ExitPath,
		}); err != nil {
			return nil, fmt.Errorf("upsert visit_summary: %w", err)
		}
	}
	return dailyDeltas, nil
}

// PurgeWebsiteRollups 在事务内清空指定站点的全部位图汇总表、永久归档基线与访次摘要（仅限显式「重置站点数据」调用）。
func (r *RollupRepo) PurgeWebsiteRollups(ctx context.Context, websiteID uuid.UUID) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	var total int64
	if n, err := q.DeleteSiteTZDailyBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete site_tz_uv_daily by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteSiteArchiveTotalsBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete site_archive_totals by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteUTCHourlyBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete cagg_uv_hourly by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteDimHourlyBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete dim_uv_hourly by site: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteVisitSummaryBySite(ctx, websiteID); err != nil {
		return 0, fmt.Errorf("delete visit_summary by site: %w", err)
	} else {
		total += n
	}
	return total, nil
}

// PurgeExpiredDimHourlyBatch 按单批上限清理超期维度小时位图（短事务友好）。
func (r *RollupRepo) PurgeExpiredDimHourlyBatch(ctx context.Context, dimCutoff time.Time, batchLimit int32) (int64, error) {
	q, tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if _, dropErr := database.DropHypertableChunks(ctx, tx, "analytics_dim_uv_hourly", dimCutoff.UTC()); dropErr != nil {
		return 0, fmt.Errorf("drop expired dim_uv_hourly chunks: %w", dropErr)
	}
	if batchLimit <= 0 {
		batchLimit = 10000
	}
	n, err := q.DeleteExpiredDimHourlyBatch(ctx, db.DeleteExpiredDimHourlyBatchParams{
		UtcHour: dimCutoff.UTC(),
		Limit:   batchLimit,
	})
	if err != nil {
		return 0, fmt.Errorf("delete expired dim_uv_hourly batch: %w", err)
	}
	return n, nil
}

// PurgeExpiredVisitSummaryBatch 按单批上限清理超期访次摘要（短事务友好）；超表模式下优先整块回收过期分片。
func (r *RollupRepo) PurgeExpiredVisitSummaryBatch(ctx context.Context, detailCutoff time.Time, batchLimit int32) (int64, error) {
	q, tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if _, dropErr := database.DropHypertableChunks(ctx, tx, "analytics_visit_summary", detailCutoff.UTC()); dropErr != nil {
		return 0, fmt.Errorf("drop expired visit_summary chunks: %w", dropErr)
	}
	if batchLimit <= 0 {
		batchLimit = 10000
	}
	n, err := q.DeleteExpiredVisitSummaryBatch(ctx, db.DeleteExpiredVisitSummaryBatchParams{
		StartedAt: detailCutoff.UTC(),
		Limit:     batchLimit,
	})
	if err != nil {
		return 0, fmt.Errorf("delete expired visit_summary batch: %w", err)
	}
	return n, nil
}

// PurgeExpiredUTCHourly 清理早于 hourlyCutoff 的全站 UTC 小时位图；超表模式下优先整块回收过期分片。
func (r *RollupRepo) PurgeExpiredUTCHourly(ctx context.Context, hourlyCutoff time.Time) (int64, error) {
	q, tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if _, dropErr := database.DropHypertableChunks(ctx, tx, "analytics_cagg_uv_hourly", hourlyCutoff.UTC()); dropErr != nil {
		return 0, fmt.Errorf("drop expired cagg_uv_hourly chunks: %w", dropErr)
	}
	n, err := q.DeleteExpiredUTCHourly(ctx, hourlyCutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("delete expired cagg_uv_hourly: %w", err)
	}
	return n, nil
}

// ListWebsitesWithExpiredSiteTZDaily 列出存在早于 safeSummaryLocalDay 日汇总行的站点列表。
func (r *RollupRepo) ListWebsitesWithExpiredSiteTZDaily(ctx context.Context, safeSummaryLocalDay time.Time) ([]uuid.UUID, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	return q.ListWebsitesWithExpiredSiteTZDaily(ctx, safeSummaryLocalDay)
}

// FoldExpiredSiteTZDailyForSite 在单事务内将指定站点早于 safeSummaryLocalDay 的日汇总行原子折叠进永久总计基线后再删除，
// 确保即使日汇总表按策略清理，开站至今总 PV / 精确总 UV / 事件 / 访次统计仍永不丢失且零重复计数。
func (r *RollupRepo) FoldExpiredSiteTZDailyForSite(ctx context.Context, websiteID uuid.UUID, safeSummaryLocalDay time.Time, now time.Time) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := q.ListExpiredSiteTZDailyBySiteForUpdate(ctx, db.ListExpiredSiteTZDailyBySiteForUpdateParams{
		WebsiteID: websiteID,
		LocalDay:  safeSummaryLocalDay,
	})
	if err != nil {
		return 0, fmt.Errorf("list expired site_tz_uv_daily for fold: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}

	mergedBM := roaring.New()
	var pv, ev, visits, bounces, durSec int64
	firstDay := rows[0].LocalDay
	archivedBefore := safeSummaryLocalDay

	prev, err := q.GetSiteArchiveTotalsForUpdate(ctx, websiteID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("get site_archive_totals for update: %w", err)
	}
	if err == nil {
		prevBM, decErr := decodeBitmap(prev.UvBm)
		if decErr != nil {
			return 0, decErr
		}
		mergedBM.Or(prevBM)
		pv = prev.Pageviews
		ev = prev.Events
		visits = prev.Visits
		bounces = prev.Bounces
		durSec = prev.TotalDurationSec
		if prev.FirstDay.Before(firstDay) {
			firstDay = prev.FirstDay
		}
		if prev.ArchivedBeforeDay.After(archivedBefore) {
			archivedBefore = prev.ArchivedBeforeDay
		}
	}

	for _, row := range rows {
		dayBM, decErr := decodeBitmap(row.UvBm)
		if decErr != nil {
			return 0, decErr
		}
		mergedBM.Or(dayBM)
		pv += row.Pageviews
		ev += row.Events
		visits += row.Visits
		bounces += row.Bounces
		durSec += row.TotalDurationSec
		if row.LocalDay.Before(firstDay) {
			firstDay = row.LocalDay
		}
	}

	rawBM, encErr := encodeBitmap(mergedBM)
	if encErr != nil {
		return 0, encErr
	}
	if err := q.UpsertSiteArchiveTotals(ctx, db.UpsertSiteArchiveTotalsParams{
		WebsiteID:         websiteID,
		FirstDay:          firstDay,
		ArchivedBeforeDay: archivedBefore,
		UvBm:              rawBM,
		Pageviews:         pv,
		Events:            ev,
		Visits:            visits,
		Bounces:           bounces,
		TotalDurationSec:  durSec,
		UpdatedAt:         now.UTC(),
	}); err != nil {
		return 0, fmt.Errorf("upsert site_archive_totals: %w", err)
	}

	deleted, err := q.DeleteExpiredSiteTZDailyBySite(ctx, db.DeleteExpiredSiteTZDailyBySiteParams{
		WebsiteID: websiteID,
		LocalDay:  safeSummaryLocalDay,
	})
	if err != nil {
		return 0, fmt.Errorf("delete folded site_tz_uv_daily: %w", err)
	}
	return deleted, nil
}

// PreviewRollupRetention 在只读事务内预估当前保留策略下各汇总表待清理、待折叠与保留行数。
func (r *RollupRepo) PreviewRollupRetention(
	ctx context.Context,
	dimCutoff, detailCutoff time.Time,
	hourlyCutoff, safeSummaryLocalDay *time.Time,
) (rollupdomain.RollupPreviewCounts, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return rollupdomain.RollupPreviewCounts{}, err
	}
	var out rollupdomain.RollupPreviewCounts
	if out.DimRowsToDelete, err = q.CountExpiredDimHourly(ctx, dimCutoff.UTC()); err != nil {
		return out, fmt.Errorf("count expired dim_uv_hourly: %w", err)
	}
	if out.VisitRowsToDelete, err = q.CountExpiredVisitSummary(ctx, detailCutoff.UTC()); err != nil {
		return out, fmt.Errorf("count expired visit_summary: %w", err)
	}
	if hourlyCutoff != nil {
		if out.HourlyRowsToDelete, err = q.CountExpiredUTCHourly(ctx, hourlyCutoff.UTC()); err != nil {
			return out, fmt.Errorf("count expired cagg_uv_hourly: %w", err)
		}
	}
	totalDaily, err := q.CountAllSiteTZDaily(ctx)
	if err != nil {
		return out, fmt.Errorf("count all site_tz_uv_daily: %w", err)
	}
	if safeSummaryLocalDay != nil {
		if out.DailyRowsToFold, err = q.CountExpiredSiteTZDaily(ctx, *safeSummaryLocalDay); err != nil {
			return out, fmt.Errorf("count expired site_tz_uv_daily: %w", err)
		}
	}
	out.DailyRowsPreserved = totalDaily - out.DailyRowsToFold
	if out.DailyRowsPreserved < 0 {
		out.DailyRowsPreserved = 0
	}
	if out.ArchiveSitesCount, err = q.CountSiteArchiveTotals(ctx); err != nil {
		return out, fmt.Errorf("count site_archive_totals: %w", err)
	}
	return out, nil
}

// ListDailyRowsMissingVisitStats 列出尚未补齐访次统计的历史日汇总行坐标，供清理明细前无损回填。
func (r *RollupRepo) ListDailyRowsMissingVisitStats(ctx context.Context, maxLocalDay time.Time, limit int32) ([]rollupdomain.MissingDailyVisitRow, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := q.ListDailyRowsMissingVisitStats(ctx, db.ListDailyRowsMissingVisitStatsParams{
		LocalDay: maxLocalDay,
		Limit:    limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list daily rows missing visit stats: %w", err)
	}
	out := make([]rollupdomain.MissingDailyVisitRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, rollupdomain.MissingDailyVisitRow{
			WebsiteID:      row.WebsiteID,
			ReportTimezone: row.ReportTimezone,
			LocalDay:       row.LocalDay,
		})
	}
	return out, nil
}

// GetEarliestPendingBackfillDay 查询仍未完成访次统计回填的最早自然日，供留存清理设置前置删除闸门。
func (r *RollupRepo) GetEarliestPendingBackfillDay(ctx context.Context, maxLocalDay time.Time) (*time.Time, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	day, err := q.GetEarliestPendingBackfillDay(ctx, maxLocalDay)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get earliest pending backfill day: %w", err)
	}
	d := day.UTC()
	return &d, nil
}

// ApplyDailyVisitStatsBackfill 幂等回填单日访次/跳出/停留秒数（仅当尚未回填且 visits=0 有流量时生效）。
func (r *RollupRepo) ApplyDailyVisitStatsBackfill(
	ctx context.Context,
	websiteID uuid.UUID,
	localDay time.Time,
	visits, bounces, durationSec int64,
	now time.Time,
) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return q.UpdateSiteTZDailyVisitStats(ctx, db.UpdateSiteTZDailyVisitStatsParams{
		WebsiteID:        websiteID,
		LocalDay:         localDay,
		Visits:           visits,
		Bounces:          bounces,
		TotalDurationSec: durationSec,
		UpdatedAt:        now.UTC(),
	})
}

// MarkDailyVisitStatsBackfilled 将无原始明细可回填的历史孤行标记为已确认回填，避免阻断后续留存清理闸门。
func (r *RollupRepo) MarkDailyVisitStatsBackfilled(ctx context.Context, websiteID uuid.UUID, localDay time.Time, now time.Time) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return q.MarkSiteTZDailyVisitBackfilled(ctx, db.MarkSiteTZDailyVisitBackfilledParams{
		WebsiteID: websiteID,
		LocalDay:  localDay,
		UpdatedAt: now.UTC(),
	})
}

// AdvanceDimCompleteSince 在删除超期维表行前推进维表完整覆盖起始水位，防止半删小时桶被误路由。
func (r *RollupRepo) AdvanceDimCompleteSince(ctx context.Context, cutoffHour, now time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	return q.AdvanceDimCompleteSince(ctx, db.AdvanceDimCompleteSinceParams{
		DimCompleteSince: pgtype.Timestamptz{Time: cutoffHour.UTC().Truncate(time.Hour), Valid: true},
		UpdatedAt:        now.UTC(),
	})
}

// AdvanceHourlyCompleteSince 在删除超期全站小时位图前推进小时表完整覆盖起始水位。
func (r *RollupRepo) AdvanceHourlyCompleteSince(ctx context.Context, cutoffHour, now time.Time) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	return q.AdvanceHourlyCompleteSince(ctx, db.AdvanceHourlyCompleteSinceParams{
		HourlyCompleteSince: pgtype.Timestamptz{Time: cutoffHour.UTC().Truncate(time.Hour), Valid: true},
		UpdatedAt:           now.UTC(),
	})
}

func encodeBitmap(bm *roaring.Bitmap) ([]byte, error) {
	bm.RunOptimize()
	return bm.ToBytes()
}

func decodeBitmap(raw []byte) (*roaring.Bitmap, error) {
	bm := roaring.New()
	if len(raw) == 0 {
		return bm, nil
	}
	if _, err := bm.ReadFrom(bytes.NewReader(raw)); err != nil {
		return nil, fmt.Errorf("decode roaring bitmap: %w", err)
	}
	return bm, nil
}
