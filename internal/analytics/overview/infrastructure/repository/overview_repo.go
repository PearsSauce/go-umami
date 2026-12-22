package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	overviewdomain "umami-go/internal/analytics/overview/domain"
	"umami-go/internal/analytics/overview/infrastructure/repository/builder"
	"umami-go/internal/analytics/overview/infrastructure/repository/db"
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

// QuerySiteDataBounds 经主键 B-tree O(log N) 索引定位获取站点各层数据的最早时间水位。
func (r *OverviewRepo) QuerySiteDataBounds(ctx context.Context, websiteID uuid.UUID) (overviewdomain.SiteDataBounds, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.SiteDataBounds{}, err
	}
	row, err := db.New(tx).GetSiteDataBounds(ctx, websiteID)
	if err != nil {
		return overviewdomain.SiteDataBounds{}, fmt.Errorf("query site data bounds: %w", err)
	}
	out := overviewdomain.SiteDataBounds{
		ArchiveFirstDay:        row.FirstDay,
		ArchivedBeforeDay:      row.ArchivedBeforeDay,
		DimCompleteSince:       row.DimCompleteSince,
		DimEventsCompleteSince: row.DimEventsCompleteSince,
		HourlyCompleteSince:    row.HourlyCompleteSince,
		DetailCompleteSince:    row.DetailCompleteSince,
		DailyBackfillPending:   row.DailyBackfillPending,
		HistoryGap:             row.HistoryGap,
	}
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

// QuerySiteLifetime 在同一语句中读取归档与日汇总，避免并发折叠历史时漏掉一批数据。
func (r *OverviewRepo) QuerySiteLifetime(
	ctx context.Context,
	websiteID uuid.UUID,
	siteTZ string,
	includeSeries bool,
) (overviewdomain.OverviewResult, overviewdomain.SiteLifetimeTotals, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, err
	}
	if strings.TrimSpace(siteTZ) == "" {
		siteTZ = "UTC"
	}
	if _, err := time.LoadLocation(siteTZ); err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, overviewdomain.ErrInvalidTimezone
	}
	rows, err := tx.Query(ctx, db.ListSiteHistory, websiteID, nil, nil)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, fmt.Errorf("query lifetime history: %w", err)
	}
	defer rows.Close()
	out, totals, err := collectSiteHistory(rows, websiteID, siteTZ, includeSeries, true)
	if err != nil || totals.FirstDay != "" {
		return out, totals, err
	}

	// 存量日汇总回填期间或首次汇总前，尚无可用汇总时通过原始事件读取全部时间。
	allStart := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	allEnd := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	raw, err := r.QueryHypercoreExact(ctx, websiteID, siteTZ, allStart, allEnd, nil)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, err
	}
	vs, err := r.QueryVisitSummaryStats(ctx, websiteID, allStart, allEnd, nil)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, err
	}
	raw.Stats.Visits = vs.Visits
	raw.Stats.Bounces = vs.Bounces
	raw.Stats.TotalDurationSec = vs.TotalDurationSec
	raw.Granularity = "day"
	first := ""
	if len(raw.Series) > 0 {
		first = raw.Series[0].Date
	}
	return raw, lifetimeTotals(raw.Stats, first, ""), nil
}

// QuerySiteTZBitmap 对应站点主报表时区自然日，半开查询窗的末日取 end 前一个瞬间所属的当地日期。
func (r *OverviewRepo) QuerySiteTZBitmap(ctx context.Context, websiteID uuid.UUID, siteTZ string, start, end time.Time) (overviewdomain.OverviewResult, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.OverviewResult{}, err
	}
	loc, err := time.LoadLocation(siteTZ)
	if err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.ErrInvalidTimezone
	}
	startDay := start.In(loc).Format(time.DateOnly)
	endDay := end.Add(-time.Nanosecond).In(loc).Format(time.DateOnly)
	rows, err := tx.Query(ctx, db.ListSiteHistory, websiteID, startDay, endDay)
	if err != nil {
		return overviewdomain.OverviewResult{}, fmt.Errorf("query site history: %w", err)
	}
	defer rows.Close()
	out, _, err := collectSiteHistory(rows, websiteID, siteTZ, true, false)
	return out, err
}

// collectSiteHistory 按日有序解码位图，按月汇总只保留当前月并集，避免长窗口驻留全部历史位图。
func collectSiteHistory(rows pgx.Rows, websiteID uuid.UUID, siteTZ string, includeSeries, allTime bool) (overviewdomain.OverviewResult, overviewdomain.SiteLifetimeTotals, error) {
	stats := overviewdomain.OverviewStats{WebsiteID: websiteID, Timezone: siteTZ, RouteUsed: overviewdomain.RouteSiteTZBitmap}
	union := roaring.New()
	month := roaring.New()
	var firstDay, archivedBefore string
	series := make([]overviewdomain.TimeSeriesPoint, 0)
	var months []overviewdomain.TimeSeriesPoint
	const monthlyThreshold = 180
	for rows.Next() {
		var item db.ListSiteHistoryRow
		if err := rows.Scan(&item.LocalDay, &item.ArchivedBefore, &item.UvBm, &item.Pageviews, &item.Events,
			&item.Visits, &item.Bounces, &item.TotalDurationSec); err != nil {
			return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, fmt.Errorf("scan site history: %w", err)
		}
		bm, err := decodeBitmap(item.UvBm)
		if err != nil {
			return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, err
		}
		day := item.LocalDay.Time.Format(time.DateOnly)
		if firstDay == "" {
			firstDay = day
		}
		union.Or(bm)
		stats.Pageviews += item.Pageviews
		stats.Events += item.Events
		stats.Visits += item.Visits
		stats.Bounces += item.Bounces
		stats.TotalDurationSec += item.TotalDurationSec
		if item.ArchivedBefore != "" {
			// 归档基线代表整个历史区间，不能将全部指标错误计入首日。
			archivedBefore = item.ArchivedBefore
			continue
		}
		if !includeSeries {
			continue
		}
		if !allTime || len(series) <= monthlyThreshold {
			series = append(series, overviewdomain.TimeSeriesPoint{
				Date: day, Pageviews: item.Pageviews, Visitors: bm.GetCardinality(),
			})
		}
		if allTime {
			key := day[:7]
			if len(months) == 0 || months[len(months)-1].Date != key {
				month.Clear()
				months = append(months, overviewdomain.TimeSeriesPoint{Date: key})
			}
			month.Or(bm)
			current := &months[len(months)-1]
			current.Pageviews += item.Pageviews
			current.Visitors = month.GetCardinality()
		}
	}
	if err := rows.Err(); err != nil {
		return overviewdomain.OverviewResult{}, overviewdomain.SiteLifetimeTotals{}, err
	}
	stats.Visitors = union.GetCardinality()
	granularity := "day"
	if allTime && len(series) > monthlyThreshold {
		granularity, series = "month", months
	}
	out := overviewdomain.OverviewResult{Stats: stats, Granularity: granularity, Series: series}
	return out, lifetimeTotals(stats, firstDay, archivedBefore), nil
}

func lifetimeTotals(stats overviewdomain.OverviewStats, firstDay, archivedBefore string) overviewdomain.SiteLifetimeTotals {
	return overviewdomain.SiteLifetimeTotals{
		WebsiteID: stats.WebsiteID, Timezone: stats.Timezone, FirstDay: firstDay, ArchivedBefore: archivedBefore,
		Pageviews: stats.Pageviews, Events: stats.Events, Visitors: stats.Visitors,
		Visits: stats.Visits, Bounces: stats.Bounces, TotalDurationSec: stats.TotalDurationSec,
	}
}

// HasDimHourlyOverflow 查询指定站点与维度在 [start, end) 窗口内是否触发过高基数溢出保护，
// 命中时由路由层透明回落 RouteHypercoreExact 保证精确 UV 与筛选零失真。
func (r *OverviewRepo) HasDimHourlyOverflow(
	ctx context.Context,
	websiteID uuid.UUID,
	dimType int16,
	start, end time.Time,
) (bool, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return false, err
	}
	var overflow bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM analytics_dim_hourly_overflow
			WHERE website_id = $1
			  AND dim_type = $2
			  AND utc_hour >= $3
			  AND utc_hour < $4
		)
	`, websiteID, dimType, start.UTC(), end.UTC()).Scan(&overflow); err != nil {
		return false, fmt.Errorf("query dim_hourly_overflow: %w", err)
	}
	return overflow, nil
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
			SELECT utc_hour, uv_bm, pageviews, events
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

// QueryVisitSummaryStats 按 visit_id 聚合查询窗与受控白名单筛选条件下的精确访问次数、跳出次数与总停留秒数，
// 替代前端抽样估算并保障筛选态与高流量站点 KPI 精确一致。
func (r *OverviewRepo) QueryVisitSummaryStats(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	filters []overviewdomain.FilterClause,
) (overviewdomain.VisitSummaryStats, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.VisitSummaryStats{}, err
	}
	whereExtra, extraArgs, err := builder.BuildWhereSQL(filters, 4)
	if err != nil {
		return overviewdomain.VisitSummaryStats{}, err
	}
	args := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	// #nosec G202 -- whereExtra 仅由受控白名单列与占位符拼装，无用户输入拼接。
	sqlStr := `
		SELECT
			COALESCE(COUNT(*), 0)::bigint AS visits,
			COALESCE(COUNT(*) FILTER (WHERE pv_count <= 1), 0)::bigint AS bounces,
			ROUND(COALESCE(SUM(EXTRACT(EPOCH FROM (max_ts - min_ts))), 0))::bigint AS total_duration_sec
		FROM (
			SELECT
				visit_id,
				COUNT(*) FILTER (WHERE event_type = 1) AS pv_count,
				MIN(created_at) AS min_ts,
				MAX(created_at) AS max_ts
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3` + whereExtra + `
			GROUP BY visit_id
		) v`

	var out overviewdomain.VisitSummaryStats
	if err := tx.QueryRow(ctx, sqlStr, args...).Scan(&out.Visits, &out.Bounces, &out.TotalDurationSec); err != nil {
		return overviewdomain.VisitSummaryStats{}, fmt.Errorf("query visit summary stats: %w", err)
	}
	return out, nil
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

// QueryMetrics 按静态白名单维度列输出 Top-N 精确 UV 与 PV 排行（严禁拼接未白名单列名，规范 §8.1）。
func (r *OverviewRepo) QueryMetrics(
	ctx context.Context,
	websiteID uuid.UUID,
	dimension string,
	start, end time.Time,
	filters []overviewdomain.FilterClause,
	limit int32,
) ([]overviewdomain.MetricItem, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	meta, ok := builder.LookupColumn(dimension)
	if !ok {
		return nil, overviewdomain.ErrUnsupportedFilter
	}
	whereExtra, extraArgs, err := builder.BuildWhereSQL(filters, 4)
	if err != nil {
		return nil, err
	}
	limitArgIdx := 4 + len(extraArgs)
	args := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	args = append(args, limit)

	// #nosec G202 -- meta.SQLIdent 与 whereExtra 均来自静态白名单列与参数占位符。
	var sqlStr string
	switch meta.SQLIdent {
	case "city":
		sqlStr = fmt.Sprintf(`
			SELECT
				COALESCE(NULLIF(city, ''), '(direct)') AS dim_val,
				COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pageviews,
				COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors,
				CASE WHEN NULLIF(city, '') IS NULL THEN '' ELSE COALESCE(country, '') END AS geo_country,
				CASE WHEN NULLIF(city, '') IS NULL THEN '' ELSE COALESCE(region, '') END AS geo_region,
				AVG(latitude) AS geo_lat,
				AVG(longitude) AS geo_lng
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3%s
			GROUP BY dim_val, geo_country, geo_region
			ORDER BY visitors DESC, pageviews DESC, dim_val ASC
			LIMIT $%d
		`, whereExtra, limitArgIdx)
	case "region":
		sqlStr = fmt.Sprintf(`
			SELECT
				COALESCE(NULLIF(region, ''), '(direct)') AS dim_val,
				COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pageviews,
				COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors,
				CASE WHEN NULLIF(region, '') IS NULL THEN '' ELSE COALESCE(country, '') END AS geo_country
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3%s
			GROUP BY dim_val, geo_country
			ORDER BY visitors DESC, pageviews DESC, dim_val ASC
			LIMIT $%d
		`, whereExtra, limitArgIdx)
	case "event_name":
		// 自定义事件仅存在于 event_type = 2 且 event_name 非空行；过滤页面浏览空值避免回显 (direct)，并以事件触发次数作为计数列。
		sqlStr = fmt.Sprintf(`
			SELECT
				event_name AS dim_val,
				COUNT(*)::bigint AS pageviews,
				COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3
			  AND event_type = 2
			  AND NULLIF(event_name, '') IS NOT NULL%s
			GROUP BY 1
			ORDER BY visitors DESC, pageviews DESC, dim_val ASC
			LIMIT $%d
		`, whereExtra, limitArgIdx)
	default:
		sqlStr = fmt.Sprintf(`
			SELECT
				COALESCE(NULLIF(%s, ''), '(direct)') AS dim_val,
				COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::bigint AS pageviews,
				COALESCE(COUNT(DISTINCT session_seq), 0)::bigint AS visitors
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3%s
			GROUP BY 1
			ORDER BY visitors DESC, pageviews DESC, dim_val ASC
			LIMIT $%d
		`, meta.SQLIdent, whereExtra, limitArgIdx)
	}

	rows, err := tx.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, fmt.Errorf("query overview metrics (%s): %w", dimension, err)
	}
	defer rows.Close()

	out := make([]overviewdomain.MetricItem, 0)
	for rows.Next() {
		var item overviewdomain.MetricItem
		switch meta.SQLIdent {
		case "city":
			if err := rows.Scan(&item.Value, &item.Pageviews, &item.Visitors, &item.Country, &item.Region, &item.Latitude, &item.Longitude); err != nil {
				return nil, err
			}
		case "region":
			if err := rows.Scan(&item.Value, &item.Pageviews, &item.Visitors, &item.Country); err != nil {
				return nil, err
			}
		default:
			if err := rows.Scan(&item.Value, &item.Pageviews, &item.Visitors); err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// QuerySessions 按 visit_id 分页查询会话摘要明细（含地理、环境、事件数、受控白名单筛选、关键词过滤与精确总数）。
func (r *OverviewRepo) QuerySessions(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	filter overviewdomain.DetailsFilter,
	limit, offset int32,
) (overviewdomain.SessionPage, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.SessionPage{}, err
	}
	whereExtra, extraArgs, err := builder.BuildWhereSQL(filter.Filters, 4)
	if err != nil {
		return overviewdomain.SessionPage{}, err
	}
	args := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	nextIdx := 4 + len(extraArgs)

	searchClause := ""
	if q := strings.TrimSpace(filter.Search); q != "" {
		pattern := "%" + escapeLikePattern(q) + "%"
		searchClause = fmt.Sprintf(
			`WHERE entry_path ILIKE $%d ESCAPE '\' OR exit_path ILIKE $%d ESCAPE '\' OR browser ILIKE $%d ESCAPE '\' OR os ILIKE $%d ESCAPE '\' OR country ILIKE $%d ESCAPE '\' OR region ILIKE $%d ESCAPE '\' OR city ILIKE $%d ESCAPE '\'`,
			nextIdx, nextIdx, nextIdx, nextIdx, nextIdx, nextIdx, nextIdx,
		)
		args = append(args, pattern)
		nextIdx++
	}
	limitIdx := nextIdx
	offsetIdx := nextIdx + 1
	args = append(args, limit, offset)

	// #nosec G202 -- whereExtra 与 searchClause 仅由受控白名单列与参数占位符拼装。
	sqlStr := fmt.Sprintf(`
		WITH filtered_visits AS (
			SELECT
				visit_id,
				MAX(session_seq)::integer AS session_seq,
				MIN(created_at) AS started_at,
				MAX(created_at) AS ended_at,
				COALESCE(COUNT(*) FILTER (WHERE event_type = 1), 0)::integer AS pageviews,
				COALESCE(COUNT(*) FILTER (WHERE event_type = 2), 0)::integer AS events,
				COALESCE((ARRAY_AGG(url_path ORDER BY created_at ASC, event_id ASC))[1], '') AS entry_path,
				COALESCE((ARRAY_AGG(url_path ORDER BY created_at DESC, event_id DESC))[1], '') AS exit_path,
				COALESCE(MAX(NULLIF(browser, '')), '') AS browser,
				COALESCE(MAX(NULLIF(os, '')), '') AS os,
				COALESCE(MAX(NULLIF(device, '')), '') AS device,
				COALESCE(MAX(NULLIF(country, '')), '') AS country,
				COALESCE(MAX(NULLIF(region, '')), '') AS region,
				COALESCE(MAX(NULLIF(city, '')), '') AS city,
				COALESCE(MAX(NULLIF(referrer_domain, '')), '') AS referrer_domain
			FROM ingest_website_events
			WHERE website_id = $1
			  AND created_at >= $2
			  AND created_at < $3%s
			GROUP BY visit_id
		)
		SELECT
			visit_id, session_seq, started_at, ended_at, pageviews, events,
			entry_path, exit_path, browser, os, device, country, region, city, referrer_domain,
			COUNT(*) OVER()::bigint AS total_count
		FROM filtered_visits
		%s
		ORDER BY started_at DESC, visit_id DESC
		LIMIT $%d OFFSET $%d
	`, whereExtra, searchClause, limitIdx, offsetIdx)

	rows, err := tx.Query(ctx, sqlStr, args...)
	if err != nil {
		return overviewdomain.SessionPage{}, fmt.Errorf("query session summaries: %w", err)
	}
	defer rows.Close()

	out := make([]overviewdomain.SessionSummaryItem, 0)
	var total int64
	for rows.Next() {
		var item overviewdomain.SessionSummaryItem
		if err := rows.Scan(
			&item.VisitID,
			&item.SessionSeq,
			&item.StartedAt,
			&item.EndedAt,
			&item.Pageviews,
			&item.Events,
			&item.EntryPath,
			&item.ExitPath,
			&item.Browser,
			&item.OS,
			&item.Device,
			&item.Country,
			&item.Region,
			&item.City,
			&item.ReferrerDomain,
			&total,
		); err != nil {
			return overviewdomain.SessionPage{}, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return overviewdomain.SessionPage{}, err
	}
	return overviewdomain.SessionPage{Total: total, Items: out}, nil
}

// QueryEvents 分页查询 ingest_website_events 事件明细（显式列 + 受控白名单筛选 + 事件类型/会话追踪 + LIMIT/OFFSET + 总数）。
func (r *OverviewRepo) QueryEvents(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	filter overviewdomain.DetailsFilter,
	limit, offset int32,
) (overviewdomain.EventPage, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.EventPage{}, err
	}
	whereExtra, extraArgs, err := builder.BuildWhereSQL(filter.Filters, 4)
	if err != nil {
		return overviewdomain.EventPage{}, err
	}
	args := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	nextIdx := 4 + len(extraArgs)

	var extraPreds strings.Builder
	extraPreds.WriteString(whereExtra)
	if filter.EventType == 1 || filter.EventType == 2 {
		fmt.Fprintf(&extraPreds, " AND event_type = $%d", nextIdx)
		args = append(args, filter.EventType)
		nextIdx++
	}
	if filter.VisitID != nil && *filter.VisitID != uuid.Nil {
		fmt.Fprintf(&extraPreds, " AND visit_id = $%d", nextIdx)
		args = append(args, *filter.VisitID)
		nextIdx++
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		pattern := "%" + escapeLikePattern(q) + "%"
		fmt.Fprintf(
			&extraPreds,
			` AND (url_path ILIKE $%d ESCAPE '\' OR COALESCE(event_name, '') ILIKE $%d ESCAPE '\' OR COALESCE(referrer_domain, '') ILIKE $%d ESCAPE '\' OR COALESCE(city, '') ILIKE $%d ESCAPE '\' OR COALESCE(region, '') ILIKE $%d ESCAPE '\')`,
			nextIdx, nextIdx, nextIdx, nextIdx, nextIdx,
		)
		args = append(args, pattern)
		nextIdx++
	}

	limitIdx := nextIdx
	offsetIdx := nextIdx + 1
	args = append(args, limit, offset)

	// #nosec G202 -- extraPreds 仅由静态白名单列与参数占位符拼装。
	sqlStr := fmt.Sprintf(`
		SELECT
			event_id, visit_id, session_seq, event_type, url_path,
			COALESCE(referrer_domain, ''), browser, os, device,
			COALESCE(country, ''), COALESCE(region, ''), COALESCE(city, ''),
			COALESCE(utm_source, ''), COALESCE(event_name, ''), props, created_at,
			COUNT(*) OVER()::bigint AS total_count
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3%s
		ORDER BY created_at DESC, event_id DESC
		LIMIT $%d OFFSET $%d
	`, extraPreds.String(), limitIdx, offsetIdx)

	rows, err := tx.Query(ctx, sqlStr, args...)
	if err != nil {
		return overviewdomain.EventPage{}, fmt.Errorf("query event details: %w", err)
	}
	defer rows.Close()

	out := make([]overviewdomain.EventDetailItem, 0)
	var total int64
	for rows.Next() {
		var item overviewdomain.EventDetailItem
		var rawProps []byte
		if err := rows.Scan(
			&item.EventID,
			&item.VisitID,
			&item.SessionSeq,
			&item.EventType,
			&item.URLPath,
			&item.ReferrerDomain,
			&item.Browser,
			&item.OS,
			&item.Device,
			&item.Country,
			&item.Region,
			&item.City,
			&item.UTMSource,
			&item.EventName,
			&rawProps,
			&item.CreatedAt,
			&total,
		); err != nil {
			return overviewdomain.EventPage{}, err
		}
		if len(rawProps) > 0 {
			item.Props = json.RawMessage(rawProps)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return overviewdomain.EventPage{}, err
	}
	return overviewdomain.EventPage{Total: total, Items: out}, nil
}

// QueryEventData 展开 ingest_website_events.props JSONB 对象键与值，按事件名和属性键输出精确 UV 与出现次数聚合（规范 §8.3）。
func (r *OverviewRepo) QueryEventData(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	filter overviewdomain.EventDataFilter,
) (overviewdomain.EventDataResult, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return overviewdomain.EventDataResult{}, err
	}
	whereExtra, extraArgs, err := builder.BuildWhereSQL(filter.Filters, 4)
	if err != nil {
		return overviewdomain.EventDataResult{}, err
	}

	baseArgs := append([]any{websiteID, start.UTC(), end.UTC()}, extraArgs...)
	nextIdx := 4 + len(extraArgs)

	var basePreds strings.Builder
	basePreds.WriteString(whereExtra)
	if evName := strings.TrimSpace(filter.EventName); evName != "" {
		fmt.Fprintf(&basePreds, " AND COALESCE(NULLIF(event_name, ''), '$pageview') = $%d", nextIdx)
		baseArgs = append(baseArgs, evName)
		nextIdx++
	}

	// 1. 统计命中属性分析条件的总事件数。
	// #nosec G202 -- basePreds 仅由白名单列与参数占位符拼装。
	countSQL := fmt.Sprintf(`
		SELECT COUNT(*)::bigint
		FROM ingest_website_events
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		  AND props IS NOT NULL
		  AND jsonb_typeof(props) = 'object'%s
	`, basePreds.String())

	var totalEvents int64
	if err := tx.QueryRow(ctx, countSQL, baseArgs...).Scan(&totalEvents); err != nil {
		return overviewdomain.EventDataResult{}, fmt.Errorf("count event data events: %w", err)
	}

	// 2. 属性键覆盖摘要（按事件名 + 属性键分组）。
	// #nosec G202 -- basePreds 仅由白名单列与参数占位符拼装。
	propSQL := fmt.Sprintf(`
		SELECT
			COALESCE(NULLIF(e.event_name, ''), '$pageview') AS resolved_event_name,
			kv.prop_key,
			COUNT(*)::bigint AS total_count,
			COUNT(DISTINCT kv.prop_val)::bigint AS unique_vals,
			COUNT(DISTINCT e.session_seq)::bigint AS visitors
		FROM ingest_website_events e
		CROSS JOIN LATERAL jsonb_each_text(e.props) AS kv(prop_key, prop_val)
		WHERE e.website_id = $1
		  AND e.created_at >= $2
		  AND e.created_at < $3
		  AND e.props IS NOT NULL
		  AND jsonb_typeof(e.props) = 'object'%s
		GROUP BY resolved_event_name, kv.prop_key
		ORDER BY total_count DESC, resolved_event_name ASC, kv.prop_key ASC
		LIMIT 100
	`, basePreds.String())

	propRows, err := tx.Query(ctx, propSQL, baseArgs...)
	if err != nil {
		return overviewdomain.EventDataResult{}, fmt.Errorf("query event data property summary: %w", err)
	}
	defer propRows.Close()

	properties := make([]overviewdomain.EventDataPropertySummary, 0)
	for propRows.Next() {
		var item overviewdomain.EventDataPropertySummary
		var visitors int64
		if err := propRows.Scan(&item.EventName, &item.PropertyKey, &item.Total, &item.UniqueValues, &visitors); err != nil {
			return overviewdomain.EventDataResult{}, err
		}
		if visitors > 0 {
			item.Visitors = uint64(visitors)
		}
		properties = append(properties, item)
	}
	if err := propRows.Err(); err != nil {
		return overviewdomain.EventDataResult{}, err
	}

	// 3. 具体属性值分布明细（支持按 property_key 进一步下钻）。
	itemArgs := append([]any(nil), baseArgs...)
	itemIdx := nextIdx
	var itemPreds strings.Builder
	itemPreds.WriteString(basePreds.String())
	if propKey := strings.TrimSpace(filter.PropertyKey); propKey != "" {
		fmt.Fprintf(&itemPreds, " AND kv.prop_key = $%d", itemIdx)
		itemArgs = append(itemArgs, propKey)
		itemIdx++
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	itemArgs = append(itemArgs, limit)

	// #nosec G202 -- itemPreds 仅由白名单列与参数占位符拼装。
	itemSQL := fmt.Sprintf(`
		SELECT
			COALESCE(NULLIF(e.event_name, ''), '$pageview') AS resolved_event_name,
			kv.prop_key,
			kv.prop_val,
			COUNT(*)::bigint AS total_count,
			COUNT(DISTINCT e.session_seq)::bigint AS visitors
		FROM ingest_website_events e
		CROSS JOIN LATERAL jsonb_each_text(e.props) AS kv(prop_key, prop_val)
		WHERE e.website_id = $1
		  AND e.created_at >= $2
		  AND e.created_at < $3
		  AND e.props IS NOT NULL
		  AND jsonb_typeof(e.props) = 'object'%s
		GROUP BY resolved_event_name, kv.prop_key, kv.prop_val
		ORDER BY total_count DESC, resolved_event_name ASC, kv.prop_key ASC, kv.prop_val ASC
		LIMIT $%d
	`, itemPreds.String(), itemIdx)

	itemRows, err := tx.Query(ctx, itemSQL, itemArgs...)
	if err != nil {
		return overviewdomain.EventDataResult{}, fmt.Errorf("query event data rows: %w", err)
	}
	defer itemRows.Close()

	items := make([]overviewdomain.EventDataRow, 0)
	for itemRows.Next() {
		var row overviewdomain.EventDataRow
		var visitors int64
		if err := itemRows.Scan(&row.EventName, &row.PropertyKey, &row.PropertyValue, &row.Total, &visitors); err != nil {
			return overviewdomain.EventDataResult{}, err
		}
		if visitors > 0 {
			row.Visitors = uint64(visitors)
		}
		items = append(items, row)
	}
	if err := itemRows.Err(); err != nil {
		return overviewdomain.EventDataResult{}, err
	}

	return overviewdomain.EventDataResult{
		WebsiteID:   websiteID,
		TotalEvents: totalEvents,
		Properties:  properties,
		Items:       items,
	}, nil
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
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
