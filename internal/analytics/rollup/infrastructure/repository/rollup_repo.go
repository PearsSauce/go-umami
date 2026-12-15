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

	rollupdomain "umami-go/internal/analytics/rollup/domain"
	"umami-go/internal/analytics/rollup/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// RollupRepo 实现全时区精确位图与访问摘要仓储；每个方法首行必须通过 inTx(ctx) 取事务守卫（规范 §4.2）。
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
		if prev, ok := existing[d.LocalDay.Format("2006-01-02")]; ok {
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
		if err := q.UpsertSiteTZDaily(ctx, db.UpsertSiteTZDailyParams{
			WebsiteID:      websiteID,
			ReportTimezone: d.ReportTimezone,
			LocalDay:       d.LocalDay,
			UvBm:           raw,
			Pageviews:      pv,
			Events:         ev,
			UpdatedAt:      now,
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
		}); err != nil {
			return fmt.Errorf("upsert dim_uv_hourly: %w", err)
		}
	}
	return nil
}

func (r *RollupRepo) UpsertVisitSummaries(ctx context.Context, deltas []rollupdomain.VisitDelta) error {
	q, _, err := inTx(ctx)
	if err != nil {
		return err
	}
	for _, v := range deltas {
		if err := q.UpsertVisitSummary(ctx, db.UpsertVisitSummaryParams{
			WebsiteID:  v.WebsiteID,
			StartedAt:  v.StartedAt,
			VisitID:    v.VisitID,
			SessionSeq: v.SessionSeq,
			EndedAt:    v.EndedAt,
			Pageviews:  v.Pageviews,
			EntryPath:  v.EntryPath,
			ExitPath:   v.ExitPath,
		}); err != nil {
			return fmt.Errorf("upsert visit_summary: %w", err)
		}
	}
	return nil
}

// PurgeWebsiteRollups 在事务内清空指定站点的全部位图汇总表与访次摘要。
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

// PurgeExpiredRollups 在事务内清理早于 cutoff 的位图汇总与访次摘要。
// 主时区自然日桶保留 1 天安全缓冲，避免极端时区（UTC+14 / UTC-12）当天边界被提前裁切。
func (r *RollupRepo) PurgeExpiredRollups(ctx context.Context, cutoff time.Time) (int64, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	utcCutoff := cutoff.UTC()
	safeLocalDay := time.Date(utcCutoff.Year(), utcCutoff.Month(), utcCutoff.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	var total int64
	if n, err := q.DeleteExpiredSiteTZDaily(ctx, safeLocalDay); err != nil {
		return total, fmt.Errorf("delete expired site_tz_uv_daily: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteExpiredUTCHourly(ctx, utcCutoff); err != nil {
		return total, fmt.Errorf("delete expired cagg_uv_hourly: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteExpiredDimHourly(ctx, utcCutoff); err != nil {
		return total, fmt.Errorf("delete expired dim_uv_hourly: %w", err)
	} else {
		total += n
	}
	if n, err := q.DeleteExpiredVisitSummary(ctx, utcCutoff); err != nil {
		return total, fmt.Errorf("delete expired visit_summary: %w", err)
	} else {
		total += n
	}
	return total, nil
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
