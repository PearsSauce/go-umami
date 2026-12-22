package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/jackc/pgx/v5"

	"umami-go/internal/analytics/rollup/infrastructure/repository/db"
)

// FirstPendingDailyEvent 在站点完成前保护全部可恢复的明细，供读取侧在回填期间使用同一份完整数据。
func (r *RollupRepo) FirstPendingDailyEvent(ctx context.Context) (*time.Time, error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	ts, err := q.FirstPendingDailyEvent(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ts, nil
}

// BackfillDailyStep 与增量汇总共用事务锁，避免重建日行时覆盖并发到达的增量。
// 游标与日行同时提交，重试覆盖同一日而不累加；利用时间索引直接跳过无流量日期。
func (r *RollupRepo) BackfillDailyStep(ctx context.Context, now time.Time) (progress, written bool, err error) {
	q, _, err := inTx(ctx)
	if err != nil {
		return false, false, err
	}
	locked, err := r.PrepareRollupTx(ctx)
	if err != nil || !locked {
		return false, false, err
	}
	site, err := q.LockDailyBackfill(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	cursor := db.UpdateDailyBackfillParams{WebsiteID: site.WebsiteID, NextAt: site.NextAt}
	if site.NextAt.IsZero() {
		cursor.HistoryGap, err = q.HasLostHourlyEvents(ctx, site.WebsiteID)
		if err != nil {
			return false, false, err
		}
	}
	first, err := q.NextDailyEvent(ctx, db.NextDailyEventParams{WebsiteID: site.WebsiteID, CreatedAt: site.NextAt})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, false, q.UpdateDailyBackfill(ctx, cursor)
	}
	if err != nil {
		return false, false, err
	}
	loc, err := time.LoadLocation(site.ReportTimezone)
	if err != nil {
		return false, false, fmt.Errorf("load daily backfill timezone: %w", err)
	}
	local := first.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	start := localDayStart(day, loc)
	end := localDayStart(day.AddDate(0, 0, 1), loc)
	if !end.After(first) {
		return false, false, errors.New("non-advancing daily backfill window")
	}
	batch, err := q.DailyBackfillEvents(ctx, db.DailyBackfillEventsParams{
		WebsiteID: site.WebsiteID, DayStart: start, DayEnd: end,
		ScanStart: start.Truncate(time.Hour), ScanEnd: end.Add(time.Hour - time.Nanosecond).Truncate(time.Hour),
	})
	if err != nil {
		return false, false, err
	}
	if len(batch.Seqs) > 0 {
		bm := roaring.New()
		for _, n := range batch.Seqs {
			if n > 0 {
				bm.Add(uint32(n))
			}
		}
		raw, err := encodeBitmap(bm)
		if err != nil {
			return false, false, err
		}
		n, err := q.UpsertSiteTZDaily(ctx, db.UpsertSiteTZDailyParams{
			WebsiteID: site.WebsiteID, ReportTimezone: site.ReportTimezone, LocalDay: day,
			UvBm: raw, Pageviews: batch.Pageviews, Events: batch.Events,
			Visits: batch.Visits, Bounces: batch.Bounces, TotalDurationSec: batch.DurationSec, UpdatedAt: now,
		})
		if err != nil {
			return false, false, err
		}
		written = n > 0
		cursor.HistoryGap = cursor.HistoryGap || !written
	}
	cursor.NextAt = end
	cursor.Pending = true
	return true, written, q.UpdateDailyBackfill(ctx, cursor)
}

// 少数地区在午夜进入夏令时，time.Date 可能落在前一天的 23 点。
// 此时日界为跳时后的第一个有效瞬间。
func localDayStart(day time.Time, loc *time.Location) time.Time {
	t := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if t.Format(time.DateOnly) < day.Format(time.DateOnly) {
		_, next := t.ZoneBounds()
		if !next.IsZero() {
			return next.UTC()
		}
	}
	return t.UTC()
}
