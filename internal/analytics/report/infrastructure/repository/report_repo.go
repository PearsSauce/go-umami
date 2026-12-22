package repository

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"

	reportdomain "umami-go/internal/analytics/report/domain"
	"umami-go/shared/infrastructure/database"
)

// ReportRepo 实现 analytics.report 只读分析仓储；每个方法首行必须经 inTx(ctx) 取得事务守卫（规范 §4.2）。
type ReportRepo struct{}

func NewReportRepo() *ReportRepo {
	return &ReportRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *ReportRepo) LoadFunnelEvents(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	paths, eventNames []string,
) ([]reportdomain.FunnelEvent, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if paths == nil {
		paths = []string{}
	}
	if eventNames == nil {
		eventNames = []string{}
	}
	rows, err := tx.Query(ctx, `
		SELECT session_seq, created_at, event_type, url_path, COALESCE(event_name, '')
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		  AND (
			(event_type = 1 AND url_path = ANY($4::text[]))
			OR (event_type = 2 AND event_name = ANY($5::text[]))
		  )
		ORDER BY session_seq ASC, created_at ASC
	`, websiteID, start.UTC(), end.UTC(), paths, eventNames)
	if err != nil {
		return nil, fmt.Errorf("query funnel events: %w", err)
	}
	defer rows.Close()

	out := make([]reportdomain.FunnelEvent, 0)
	for rows.Next() {
		var ev reportdomain.FunnelEvent
		if err := rows.Scan(&ev.SessionSeq, &ev.CreatedAt, &ev.EventType, &ev.URLPath, &ev.EventName); err != nil {
			return nil, fmt.Errorf("scan funnel event: %w", err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ReportRepo) LoadSiteTZDailyBitmaps(
	ctx context.Context,
	websiteID uuid.UUID,
	siteTZ string,
	start, end time.Time,
) (map[string]*roaring.Bitmap, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(siteTZ)
	if err != nil {
		return nil, reportdomain.ErrInvalidTimezone
	}
	startDay := start.In(loc).Format("2006-01-02")
	endDay := end.Add(-time.Nanosecond).In(loc).Format("2006-01-02")

	rows, err := tx.Query(ctx, `
		SELECT to_char(local_day, 'YYYY-MM-DD'), uv_bm
		FROM analytics_site_tz_uv_daily
		WHERE website_id = $1
		  AND local_day >= $2::date
		  AND local_day <= $3::date
		ORDER BY local_day ASC
	`, websiteID, startDay, endDay)
	if err != nil {
		return nil, fmt.Errorf("query site_tz daily bitmaps for retention: %w", err)
	}
	defer rows.Close()

	out := make(map[string]*roaring.Bitmap)
	for rows.Next() {
		var day string
		var rawBM []byte
		if err := rows.Scan(&day, &rawBM); err != nil {
			return nil, fmt.Errorf("scan site_tz daily bitmap: %w", err)
		}
		bm, decErr := decodeBitmap(rawBM)
		if decErr != nil {
			return nil, decErr
		}
		out[day] = bm
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ReportRepo) LoadUTCHourlySplicedBitmaps(
	ctx context.Context,
	websiteID uuid.UUID,
	viewerTZ string,
	start, end time.Time,
) (map[string]*roaring.Bitmap, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return nil, reportdomain.ErrInvalidTimezone
	}

	rows, err := tx.Query(ctx, `
		SELECT utc_hour, uv_bm
		FROM analytics_cagg_uv_hourly
		WHERE website_id = $1
		  AND utc_hour >= $2
		  AND utc_hour < $3
		ORDER BY utc_hour ASC
	`, websiteID, start.UTC(), end.UTC())
	if err != nil {
		return nil, fmt.Errorf("query utc hourly bitmaps for retention: %w", err)
	}
	defer rows.Close()

	out := make(map[string]*roaring.Bitmap)
	for rows.Next() {
		var hr time.Time
		var rawBM []byte
		if err := rows.Scan(&hr, &rawBM); err != nil {
			return nil, fmt.Errorf("scan utc hourly bitmap: %w", err)
		}
		bm, decErr := decodeBitmap(rawBM)
		if decErr != nil {
			return nil, decErr
		}
		dayKey := hr.In(loc).Format("2006-01-02")
		acc, exists := out[dayKey]
		if !exists {
			acc = roaring.New()
			out[dayKey] = acc
		}
		acc.Or(bm)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ReportRepo) LoadHypercoreDailyBitmaps(
	ctx context.Context,
	websiteID uuid.UUID,
	viewerTZ string,
	start, end time.Time,
) (map[string]*roaring.Bitmap, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := time.LoadLocation(viewerTZ); err != nil {
		return nil, reportdomain.ErrInvalidTimezone
	}

	rows, err := tx.Query(ctx, `
		SELECT DISTINCT
			to_char((created_at AT TIME ZONE $2)::date, 'YYYY-MM-DD') AS local_day,
			session_seq
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $3
		  AND created_at < $4
	`, websiteID, viewerTZ, start.UTC(), end.UTC())
	if err != nil {
		return nil, fmt.Errorf("query hypercore exact daily bitmaps for retention: %w", err)
	}
	defer rows.Close()

	out := make(map[string]*roaring.Bitmap)
	for rows.Next() {
		var day string
		var seq int32
		if err := rows.Scan(&day, &seq); err != nil {
			return nil, fmt.Errorf("scan hypercore retention row: %w", err)
		}
		if seq <= 0 {
			continue
		}
		acc, exists := out[day]
		if !exists {
			acc = roaring.New()
			out[day] = acc
		}
		acc.Add(uint32(seq))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ReportRepo) LoadAttributionEvents(
	ctx context.Context,
	websiteID uuid.UUID,
	lookbackStart, end time.Time,
) ([]reportdomain.AttributionEvent, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT
			session_seq,
			created_at,
			event_type,
			url_path,
			COALESCE(event_name, ''),
			COALESCE(referrer_domain, ''),
			COALESCE(utm_source, '')
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		ORDER BY session_seq ASC, created_at ASC, event_id ASC
	`, websiteID, lookbackStart.UTC(), end.UTC())
	if err != nil {
		return nil, fmt.Errorf("query attribution events: %w", err)
	}
	defer rows.Close()

	out := make([]reportdomain.AttributionEvent, 0)
	for rows.Next() {
		var ev reportdomain.AttributionEvent
		if err := rows.Scan(
			&ev.SessionSeq,
			&ev.CreatedAt,
			&ev.EventType,
			&ev.URLPath,
			&ev.EventName,
			&ev.ReferrerDomain,
			&ev.UTMSource,
		); err != nil {
			return nil, fmt.Errorf("scan attribution event: %w", err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryGoalsSummary 在单次只读事务内计算全站精确访客基数与各目标的达成次数及精确去重访客数。
func (r *ReportRepo) QueryGoalsSummary(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	paths, eventNames []string,
) (int64, []reportdomain.GoalCountRow, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, nil, err
	}
	if paths == nil {
		paths = []string{}
	}
	if eventNames == nil {
		eventNames = []string{}
	}

	var totalVisitors int64
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(DISTINCT session_seq)::bigint
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
	`, websiteID, start.UTC(), end.UTC()).Scan(&totalVisitors); err != nil {
		return 0, nil, fmt.Errorf("count goals total visitors: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT
			event_type,
			CASE WHEN event_type = 1 THEN url_path ELSE COALESCE(event_name, '') END AS match_value,
			COUNT(*)::bigint AS completions,
			COUNT(DISTINCT session_seq)::bigint AS visitors
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		  AND (
			(event_type = 1 AND url_path = ANY($4::text[]))
			OR (event_type = 2 AND event_name = ANY($5::text[]))
		  )
		GROUP BY event_type, match_value
	`, websiteID, start.UTC(), end.UTC(), paths, eventNames)
	if err != nil {
		return 0, nil, fmt.Errorf("query goals breakdown: %w", err)
	}
	defer rows.Close()

	out := make([]reportdomain.GoalCountRow, 0)
	for rows.Next() {
		var row reportdomain.GoalCountRow
		if err := rows.Scan(&row.EventType, &row.MatchValue, &row.Completions, &row.Visitors); err != nil {
			return 0, nil, fmt.Errorf("scan goal count row: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	return totalVisitors, out, nil
}

// LoadJourneyPageviews 在数据库侧按 visit_id 窗口折叠连续同页刷新并返回有序浏览序列。
func (r *ReportRepo) LoadJourneyPageviews(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
) ([]reportdomain.JourneyEvent, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		WITH ordered AS (
			SELECT
				visit_id,
				session_seq,
				url_path,
				created_at,
				event_id,
				LAG(url_path) OVER (PARTITION BY visit_id ORDER BY created_at ASC, event_id ASC) AS prev_path
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3
			  AND event_type = 1
		)
		SELECT visit_id, session_seq, url_path
		FROM ordered
		WHERE prev_path IS DISTINCT FROM url_path
		ORDER BY visit_id ASC, created_at ASC, event_id ASC
		LIMIT 250000
	`, websiteID, start.UTC(), end.UTC())
	if err != nil {
		return nil, fmt.Errorf("query journey pageviews: %w", err)
	}
	defer rows.Close()

	out := make([]reportdomain.JourneyEvent, 0)
	for rows.Next() {
		var ev reportdomain.JourneyEvent
		if err := rows.Scan(&ev.VisitID, &ev.SessionSeq, &ev.URLPath); err != nil {
			return nil, fmt.Errorf("scan journey event: %w", err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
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
