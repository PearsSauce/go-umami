package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/internal/analytics/report/infrastructure/repository/db"
	"umami-go/shared/common/timewindow"
)

// GetRetentionBounds 一次读取查询窗口涉及的清理水位、回填状态和未汇总批次。
func (r *ReportRepo) GetRetentionBounds(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (reportdomain.RetentionBounds, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return reportdomain.RetentionBounds{}, err
	}
	loc, err := time.LoadLocation(siteTZ)
	if err != nil {
		return reportdomain.RetentionBounds{}, reportdomain.ErrInvalidTimezone
	}
	localDay := func(t time.Time) pgtype.Date {
		return pgtype.Date{Time: timewindow.DayLabel(t, loc), Valid: true}
	}
	row, err := db.New(tx).GetRetentionBounds(ctx, db.GetRetentionBoundsParams{
		WebsiteID: websiteID, SiteTz: siteTZ, StartDay: localDay(start), EndDay: localDay(end.Add(-time.Nanosecond)),
		StartAt: pgtype.Timestamptz{Time: start, Valid: true}, EndAt: pgtype.Timestamptz{Time: end, Valid: true},
	})
	if err != nil {
		return reportdomain.RetentionBounds{}, fmt.Errorf("get retention bounds: %w", err)
	}
	var out reportdomain.RetentionBounds
	out.ArchiveFirstDay, out.ArchivedBeforeDay = row.FirstDay, row.ArchivedBeforeDay
	out.DetailCompleteSince, out.HourlyCompleteSince = row.DetailCompleteSince, row.HourlyCompleteSince
	out.DailyBackfillPending, out.HistoryGap = row.DailyBackfillPending, row.HistoryGap
	out.TimezoneChanged, out.PendingBatches = row.TimezoneChanged, row.PendingBatches
	if row.LocalDay.Valid {
		out.EarliestDailyDay = &row.LocalDay.Time
	}
	if row.UtcHour.Valid {
		out.EarliestHourlyAt = &row.UtcHour.Time
	}
	if row.CreatedAt.Valid {
		out.EarliestEventAt = &row.CreatedAt.Time
	}
	return out, nil
}

// LoadPendingRetentionBitmaps 仅补充尚未汇总的批次，按查看者日历和站点访客序号去重。
func (r *ReportRepo) LoadPendingRetentionBitmaps(ctx context.Context, websiteID uuid.UUID, viewerTZ string, start, end time.Time) (map[string]*roaring.Bitmap, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(tx).ListPendingRetentionVisitors(ctx, db.ListPendingRetentionVisitorsParams{
		WebsiteID: websiteID, ViewerTz: viewerTZ,
		StartAt: pgtype.Timestamptz{Time: start, Valid: true}, EndAt: pgtype.Timestamptz{Time: end, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list pending retention visitors: %w", err)
	}
	out := make(map[string]*roaring.Bitmap)
	for _, row := range rows {
		if row.SessionSeq <= 0 {
			continue
		}
		day := row.LocalDay.Time.Format(time.DateOnly)
		if out[day] == nil {
			out[day] = roaring.New()
		}
		out[day].Add(uint32(row.SessionSeq))
	}
	return out, nil
}
