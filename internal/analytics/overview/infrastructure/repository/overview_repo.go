package repository

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/internal/analytics/overview/infrastructure/repository/builder"
	"umami-go/shared/infrastructure/database"
)

// OverviewRepo 实现全时区精确 UV 三路线只读仓储。
// 每个方法首行通过 inTx(ctx) 取事务守卫，绝不绕过守卫直接操作连接池（规范 §4.2）。
type OverviewRepo struct{}

func NewOverviewRepo() *OverviewRepo {
	return &OverviewRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

// QuerySiteTZBitmap 读取站点主报表时区日精确位图表（覆盖 >=95% 常规无筛选整日查询）。
func (r *OverviewRepo) QuerySiteTZBitmap(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (overviewdomain.OverviewResult, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	loc, err := time.LoadLocation(siteTZ)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimezone
	}
	startDay := start.In(loc).Format("2006-01-02")
	// end 为开区间上界，取 end-1ns 所属自然日作为包含上界。
	endDay := end.Add(-time.Nanosecond).In(loc).Format("2006-01-02")

	rows, err := tx.Query(ctx, `
		SELECT to_char(local_day, 'YYYY-MM-DD'), uv_bm, pageviews, events
		FROM analytics_site_tz_uv_daily
		WHERE website_id = $1
		  AND local_day >= $2::date
		  AND local_day <= $3::date
		ORDER BY local_day ASC
	`, websiteID, startDay, endDay)
	if err != nil {
		return overviewdomain.OverviewResult{}, fmt.Errorf("query site_tz_uv_daily: %w", err)
	}
	defer rows.Close()

	union := roaring.New()
	var totalPV, totalEvents int64
	series := make([]overviewdomain.TimeSeriesPoint, 0)

	for rows.Next() {
		var day string
		var rawBM []byte
		var pv, ev int64
		if err := rows.Scan(&day, &rawBM, &pv, &ev); err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("scan site_tz_uv_daily: %w", err)
		}
		bm, decErr := decodeBitmap(rawBM)
		if decErr != nil {
			return overviewdomain.OverviewResult{}, decErr
		}
		union.Or(bm)
		totalPV += pv
		totalEvents += ev
		series = append(series, overviewdomain.TimeSeriesPoint{
			Date:      day,
			Pageviews: pv,
			Visitors:  bm.GetCardinality(),
		})
	}
	if err := rows.Err(); err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	return overviewdomain.OverviewResult{
		Stats: overviewdomain.OverviewStats{
			WebsiteID: websiteID,
			Timezone:  siteTZ,
			RouteUsed: overviewdomain.RouteSiteTZBitmap,
			Pageviews: totalPV,
			Events:    totalEvents,
			Visitors:  union.GetCardinality(),
		},
		Series: series,
	}, nil
}

// QueryUTCHourlySplice 读取全站 UTC 小时位图或单维小时位图，按查看者整点时区（含 DST）归并自然日精确 UV。
func (r *OverviewRepo) QueryUTCHourlySplice(
	ctx context.Context,
	websiteID uuid.UUID,
	viewerTZ string,
	start, end time.Time,
	singleDim *overviewdomain.FilterClause,
) (overviewdomain.OverviewResult, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	loc, err := time.LoadLocation(viewerTZ)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimezone
	}

	type dayAcc struct {
		bm *roaring.Bitmap
		pv int64
	}
	byDay := make(map[string]*dayAcc)
	union := roaring.New()
	var totalPV, totalEvents int64

	if singleDim != nil {
		meta, ok := builder.LookupColumn(singleDim.Column)
		if !ok {
			return overviewdomain.OverviewResult{}, overviewdomain.ErrUnsupportedFilter
		}
		rows, err := tx.Query(ctx, `
			SELECT utc_hour, uv_bm, pageviews
			FROM analytics_dim_uv_hourly
			WHERE website_id = $1
			  AND dim_type = $2
			  AND dim_value = $3
			  AND utc_hour >= $4
			  AND utc_hour < $5
			ORDER BY utc_hour ASC
		`, websiteID, meta.DimType, singleDim.Value, start.UTC(), end.UTC())
		if err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("query dim_uv_hourly: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var hr time.Time
			var rawBM []byte
			var pv int64
			if err := rows.Scan(&hr, &rawBM, &pv); err != nil {
				return overviewdomain.OverviewResult{}, err
			}
			bm, decErr := decodeBitmap(rawBM)
			if decErr != nil {
				return overviewdomain.OverviewResult{}, decErr
			}
			dayKey := hr.In(loc).Format("2006-01-02")
			acc, exists := byDay[dayKey]
			if !exists {
				acc = &dayAcc{bm: roaring.New()}
				byDay[dayKey] = acc
			}
			acc.bm.Or(bm)
			acc.pv += pv
			union.Or(bm)
			totalPV += pv
		}
		if err := rows.Err(); err != nil {
			return overviewdomain.OverviewResult{}, err
		}
	} else {
		rows, err := tx.Query(ctx, `
			SELECT utc_hour, uv_bm, pageviews, events
			FROM analytics_cagg_uv_hourly
			WHERE website_id = $1
			  AND utc_hour >= $2
			  AND utc_hour < $3
			ORDER BY utc_hour ASC
		`, websiteID, start.UTC(), end.UTC())
		if err != nil {
			return overviewdomain.OverviewResult{}, fmt.Errorf("query cagg_uv_hourly: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var hr time.Time
			var rawBM []byte
			var pv, ev int64
			if err := rows.Scan(&hr, &rawBM, &pv, &ev); err != nil {
				return overviewdomain.OverviewResult{}, err
			}
			bm, decErr := decodeBitmap(rawBM)
			if decErr != nil {
				return overviewdomain.OverviewResult{}, decErr
			}
			dayKey := hr.In(loc).Format("2006-01-02")
			acc, exists := byDay[dayKey]
			if !exists {
				acc = &dayAcc{bm: roaring.New()}
				byDay[dayKey] = acc
			}
			acc.bm.Or(bm)
			acc.pv += pv
			union.Or(bm)
			totalPV += pv
			totalEvents += ev
		}
		if err := rows.Err(); err != nil {
			return overviewdomain.OverviewResult{}, err
		}
	}

	keys := make([]string, 0, len(byDay))
	for k := range byDay {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	series := make([]overviewdomain.TimeSeriesPoint, 0, len(keys))
	for _, k := range keys {
		acc := byDay[k]
		series = append(series, overviewdomain.TimeSeriesPoint{
			Date:      k,
			Pageviews: acc.pv,
			Visitors:  acc.bm.GetCardinality(),
		})
	}

	return overviewdomain.OverviewResult{
		Stats: overviewdomain.OverviewStats{
			WebsiteID: websiteID,
			Timezone:  viewerTZ,
			RouteUsed: overviewdomain.RouteUTCHourlySplice,
			Pageviews: totalPV,
			Events:    totalEvents,
			Visitors:  union.GetCardinality(),
		},
		Series: series,
	}, nil
}

// QueryHypercoreExact 强制回落原始事件表执行精确 AT TIME ZONE 与受控白名单筛选（闭合非整点时区、多事件维 AND 与负向 NULL）。
func (r *OverviewRepo) QueryHypercoreExact(
	ctx context.Context,
	websiteID uuid.UUID,
	viewerTZ string,
	start, end time.Time,
	filters []overviewdomain.FilterClause,
) (overviewdomain.OverviewResult, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	if _, err := time.LoadLocation(viewerTZ); err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimezone
	}

	whereExtra, extraArgs, err := builder.BuildWhereSQL(filters, 4)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	statsArgs := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	// #nosec G202 -- whereExtra 仅由受控白名单列与占位符拼装，无用户输入拼接。
	statsSQL := `
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pageviews,
			COALESCE(COUNT(*) FILTER (WHERE event_type = 2), 0)::bigint AS events,
			COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3` + whereExtra

	var totalPV, totalEvents int64
	var totalVisitors uint64
	if err := tx.QueryRow(ctx, statsSQL, statsArgs...).Scan(&totalPV, &totalEvents, &totalVisitors); err != nil {
		return overviewdomain.OverviewResult{}, fmt.Errorf("query hypercore exact stats: %w", err)
	}

	seriesWhere, seriesExtraArgs, err := builder.BuildWhereSQL(filters, 5)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	seriesArgs := append([]any{websiteID, viewerTZ, start.UTC(), end.UTC()}, seriesExtraArgs...)
	// #nosec G202 -- seriesWhere 仅由受控白名单列与占位符拼装，无用户输入拼接。
	seriesSQL := `
		SELECT
			to_char((created_at AT TIME ZONE $2)::date, 'YYYY-MM-DD') AS day,
			COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pageviews,
			COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $3
		  AND created_at < $4` + seriesWhere + `
		GROUP BY 1
		ORDER BY 1 ASC`

	rows, err := tx.Query(ctx, seriesSQL, seriesArgs...)
	if err != nil {
		return overviewdomain.OverviewResult{}, fmt.Errorf("query hypercore exact series: %w", err)
	}
	defer rows.Close()

	series := make([]overviewdomain.TimeSeriesPoint, 0)
	for rows.Next() {
		var pt overviewdomain.TimeSeriesPoint
		if err := rows.Scan(&pt.Date, &pt.Pageviews, &pt.Visitors); err != nil {
			return overviewdomain.OverviewResult{}, err
		}
		series = append(series, pt)
	}
	if err := rows.Err(); err != nil {
		return overviewdomain.OverviewResult{}, err
	}

	return overviewdomain.OverviewResult{
		Stats: overviewdomain.OverviewStats{
			WebsiteID: websiteID,
			Timezone:  viewerTZ,
			RouteUsed: overviewdomain.RouteHypercoreExact,
			Pageviews: totalPV,
			Events:    totalEvents,
			Visitors:  totalVisitors,
		},
		Series: series,
	}, nil
}

// QueryActiveVisitors 查询近 30 分钟实时活跃精确访客数。
func (r *OverviewRepo) QueryActiveVisitors(ctx context.Context, websiteID uuid.UUID, since, now time.Time) (uint64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	var active uint64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(COUNT(DISTINCT session_seq), 0)::bigint
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at <= $3
	`, websiteID, since.UTC(), now.UTC()).Scan(&active); err != nil {
		return 0, fmt.Errorf("query active visitors: %w", err)
	}
	return active, nil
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
