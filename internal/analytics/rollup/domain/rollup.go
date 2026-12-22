package domain

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"
)

// DimType 标识维度小时倒排精确位图中的维度编码（覆盖会话维与单事件维）。
const (
	DimBrowser        int16 = 1
	DimOS             int16 = 2
	DimDevice         int16 = 3
	DimCountry        int16 = 4
	DimReferrerDomain int16 = 5
	DimURLPath        int16 = 6
	DimUTMSource      int16 = 7
	DimEventName      int16 = 8
	DimRegion         int16 = 9
	DimCity           int16 = 10
)

// DimHourlyCardinalityLimit 返回单站单 UTC 小时各维度在 analytics_dim_uv_hourly 中的最大独立值基数上限。
// 返回 0 表示低基数维度不设限；高基数维度超出上限时停止继续膨胀维表并写入溢出标记，
// 查询侧命中溢出窗口后透明回落 RouteHypercoreExact 维持 100% 精确 UV。
func DimHourlyCardinalityLimit(dimType int16) int {
	switch dimType {
	case DimURLPath, DimReferrerDomain, DimCity:
		return 500
	case DimRegion, DimUTMSource, DimEventName:
		return 300
	default:
		return 0
	}
}

// SafeBatchWatermark 是 analytics.rollup 向 ingest.event 声明的消费方窄口水位结构。
type SafeBatchWatermark struct {
	BatchID      int64
	WebsiteID    uuid.UUID
	EventCount   int32
	MinCreatedAt time.Time
	MaxCreatedAt time.Time
}

// SourceEvent 表示单条待汇总原始事件。
type SourceEvent struct {
	EventID        uuid.UUID
	WebsiteID      uuid.UUID
	SessionSeq     int32
	VisitID        uuid.UUID
	EventType      int16
	URLPath        string
	ReferrerDomain string
	Country        string
	Region         string
	City           string
	Browser        string
	OS             string
	Device         string
	UTMSource      string
	EventName      string
	CreatedAt      time.Time
}

// IngestBatchSource 为消费方声明的跨域窄口，由 cmd/fx/adapters.go 绑定至 ingest.event。
type IngestBatchSource interface {
	ClaimSafeWatermarks(ctx context.Context, limit int32) ([]SafeBatchWatermark, error)
	ListEventsByBatchIDs(ctx context.Context, websiteID uuid.UUID, batchIDs []int64) ([]SourceEvent, error)
	MarkWatermarksProcessed(ctx context.Context, batchIDs []int64) error
}

// WebsiteRollupMeta 承载异步汇总所需的站点主时区与生命周期状态。
type WebsiteRollupMeta struct {
	ReportTimezone string
	Active         bool
	ResetAt        *time.Time
}

// WebsiteTimezoneReader 为消费方声明的跨域窄口，由 cmd/fx/adapters.go 绑定至 workspace.website。
type WebsiteTimezoneReader interface {
	GetWebsiteRollupMeta(ctx context.Context, websiteID uuid.UUID) (WebsiteRollupMeta, error)
}

// SiteTZDailyDelta 表示单个站点自然日位图桶的增量（含 6 项核心指标）。
type SiteTZDailyDelta struct {
	LocalDay         time.Time
	ReportTimezone   string
	Bitmap           *roaring.Bitmap
	Pageviews        int64
	Events           int64
	Visits           int64
	Bounces          int64
	TotalDurationSec int64
}

// UTCHourlyDelta 表示单个 UTC 小时全站位图桶的增量。
type UTCHourlyDelta struct {
	UTCHour   time.Time
	Bitmap    *roaring.Bitmap
	Pageviews int64
	Events    int64
}

// DimHourlyKey 唯一标识 (utc_hour, dim_type, dim_value) 维度小时位图桶。
type DimHourlyKey struct {
	UTCHour  time.Time
	DimType  int16
	DimValue string
}

// DimHourlyDelta 表示维度小时位图桶增量（含精确 UV 位图、页面浏览与自定义事件计数）。
type DimHourlyDelta struct {
	Key       DimHourlyKey
	Bitmap    *roaring.Bitmap
	Pageviews int64
	Events    int64
}

// VisitState 表示已持久化的单次访问聚合状态，用于跨批次差分计算跳出与停留秒数变化量。
type VisitState struct {
	FirstEventAt time.Time
	EndedAt      time.Time
	Pageviews    int32
}

// VisitDelta 表示单次访问摘要的增量汇总。
type VisitDelta struct {
	WebsiteID      uuid.UUID
	VisitID        uuid.UUID
	SessionSeq     int32
	StartedAt      time.Time
	FirstEventAt   time.Time
	EndedAt        time.Time
	LocalDay       time.Time
	ReportLocation *time.Location
	Pageviews      int32
	EntryPath      string
	ExitPath       string
}

// DailyVisitStatsDelta 表示一个自然日内由访次新建或延续带来的精确差分增量。
type DailyVisitStatsDelta struct {
	Visits           int64
	Bounces          int64
	TotalDurationSec int64
}

// MissingDailyVisitRow 表示待补齐访次统计的历史日汇总行坐标。
type MissingDailyVisitRow struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
	LocalDay       time.Time
}

// RollupPreviewCounts 表示数据保留期 Dry-Run 预估的汇总层待清理与保留行数。
type RollupPreviewCounts struct {
	DimRowsToDelete    int64
	VisitRowsToDelete  int64
	HourlyRowsToDelete int64
	DailyRowsToFold    int64
	DailyRowsPreserved int64
	ArchiveSitesCount  int64
}

// AggregatedBatch 承载一批事件在纯领域层完成的全部位图与访问摘要增量。
type AggregatedBatch struct {
	SiteTZDaily []SiteTZDailyDelta
	UTCHourly   []UTCHourlyDelta
	DimHourly   []DimHourlyDelta
	Visits      []VisitDelta
}

// Repository 定义 analytics.rollup 汇总表仓储契约；实现首行必须走 inTx(ctx)。
type Repository interface {
	PrepareRollupTx(ctx context.Context) (locked bool, err error)
	MergeSiteTZDaily(ctx context.Context, websiteID uuid.UUID, deltas []SiteTZDailyDelta, now time.Time) error
	MergeUTCHourly(ctx context.Context, websiteID uuid.UUID, deltas []UTCHourlyDelta, now time.Time) error
	MergeDimHourly(ctx context.Context, websiteID uuid.UUID, deltas []DimHourlyDelta) error
	UpsertVisitSummaries(ctx context.Context, websiteID uuid.UUID, deltas []VisitDelta) (map[string]DailyVisitStatsDelta, error)
}

// RollupPurger 定义按站点重置、分层保留清理、原子折叠永久基线与历史回填的事务内仓储窄口。
type RollupPurger interface {
	FirstPendingDailyEvent(ctx context.Context) (*time.Time, error)
	BackfillDailyStep(ctx context.Context, now time.Time) (progress, written bool, err error)
	PurgeWebsiteRollups(ctx context.Context, websiteID uuid.UUID) (int64, error)
	PurgeExpiredDimHourlyBatch(ctx context.Context, dimCutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredVisitSummaryBatch(ctx context.Context, detailCutoff time.Time, batchLimit int32) (int64, error)
	PurgeExpiredUTCHourly(ctx context.Context, hourlyCutoff time.Time) (int64, error)
	ListWebsitesWithExpiredSiteTZDaily(ctx context.Context, safeSummaryLocalDay time.Time) ([]uuid.UUID, error)
	FoldExpiredSiteTZDailyForSite(ctx context.Context, websiteID uuid.UUID, safeSummaryLocalDay time.Time, now time.Time) (int64, error)
	PreviewRollupRetention(ctx context.Context, dimCutoff, detailCutoff time.Time, hourlyCutoff, safeSummaryLocalDay *time.Time) (RollupPreviewCounts, error)
	ListDailyRowsMissingVisitStats(ctx context.Context, maxLocalDay time.Time, limit int32) ([]MissingDailyVisitRow, error)
	GetEarliestPendingBackfillDay(ctx context.Context, maxLocalDay time.Time) (*time.Time, error)
	ApplyDailyVisitStatsBackfill(ctx context.Context, websiteID uuid.UUID, localDay time.Time, visits, bounces, durationSec int64, now time.Time) (int64, error)
	MarkDailyVisitStatsBackfilled(ctx context.Context, websiteID uuid.UUID, localDay time.Time, now time.Time) (int64, error)
	AdvanceDimCompleteSince(ctx context.Context, cutoffHour, now time.Time) error
	AdvanceHourlyCompleteSince(ctx context.Context, cutoffHour, now time.Time) error
}

// ComputeVisitTransitionDelta 根据访次已有持久化状态与本批增量，纯计算该访次对所属自然日的精确差分增量。
// 跳出与时长的差分由首末事件决定，跨当地午夜时需另行处理访次所在日的迁移。
func ComputeVisitTransitionDelta(prev *VisitState, incoming VisitDelta) DailyVisitStatsDelta {
	if prev == nil {
		bounces := int64(0)
		if incoming.Pageviews <= 1 {
			bounces = 1
		}
		return DailyVisitStatsDelta{
			Visits:           1,
			Bounces:          bounces,
			TotalDurationSec: roundDurationSec(incoming.FirstEventAt, incoming.EndedAt),
		}
	}

	oldBounce := int64(0)
	if prev.Pageviews <= 1 {
		oldBounce = 1
	}
	oldDur := roundDurationSec(prev.FirstEventAt, prev.EndedAt)

	newFirst := prev.FirstEventAt
	if incoming.FirstEventAt.Before(newFirst) {
		newFirst = incoming.FirstEventAt
	}
	newEnd := prev.EndedAt
	if incoming.EndedAt.After(newEnd) {
		newEnd = incoming.EndedAt
	}
	newPV := prev.Pageviews + incoming.Pageviews
	newBounce := int64(0)
	if newPV <= 1 {
		newBounce = 1
	}
	newDur := roundDurationSec(newFirst, newEnd)

	return DailyVisitStatsDelta{
		Visits:           0,
		Bounces:          newBounce - oldBounce,
		TotalDurationSec: newDur - oldDur,
	}
}

func roundDurationSec(start, end time.Time) int64 {
	if !end.After(start) {
		return 0
	}
	return int64(math.Round(end.Sub(start).Seconds()))
}

// AggregateEvents 在领域层执行无 I/O 的全时区位图与访次增量汇总。
// 直接以事件的当地日期分桶，避免非整点时区的当地午夜将同一 UTC 小时切成两日。
func AggregateEvents(reportTZ string, events []SourceEvent) (AggregatedBatch, error) {
	if reportTZ == "" {
		reportTZ = "UTC"
	}
	loc, err := time.LoadLocation(reportTZ)
	if err != nil {
		return AggregatedBatch{}, fmt.Errorf("load site report_timezone %q: %w", reportTZ, err)
	}
	if len(events) == 0 {
		return AggregatedBatch{}, nil
	}

	dailyMap := make(map[string]*SiteTZDailyDelta)
	hourlyMap := make(map[time.Time]*UTCHourlyDelta)
	dimMap := make(map[DimHourlyKey]*DimHourlyDelta)
	visitMap := make(map[uuid.UUID]*VisitDelta)

	for _, ev := range events {
		if ev.SessionSeq <= 0 {
			continue
		}
		seq := uint32(ev.SessionSeq)
		isPV := ev.EventType == 1
		evUTC := ev.CreatedAt.UTC()

		localTs := evUTC.In(loc)
		dayKey := localTs.Format("2006-01-02")
		localDayDate := time.Date(localTs.Year(), localTs.Month(), localTs.Day(), 0, 0, 0, 0, time.UTC)
		d, ok := dailyMap[dayKey]
		if !ok {
			d = &SiteTZDailyDelta{
				LocalDay:       localDayDate,
				ReportTimezone: reportTZ,
				Bitmap:         roaring.New(),
			}
			dailyMap[dayKey] = d
		}
		d.Bitmap.Add(seq)
		if isPV {
			d.Pageviews++
		} else {
			d.Events++
		}

		utcHr := evUTC.Truncate(time.Hour)
		h, ok := hourlyMap[utcHr]
		if !ok {
			h = &UTCHourlyDelta{
				UTCHour: utcHr,
				Bitmap:  roaring.New(),
			}
			hourlyMap[utcHr] = h
		}
		h.Bitmap.Add(seq)
		if isPV {
			h.Pageviews++
		} else {
			h.Events++
		}

		addDim := func(dimType int16, val string) {
			if val == "" {
				return
			}
			dk := DimHourlyKey{UTCHour: utcHr, DimType: dimType, DimValue: val}
			dd, exists := dimMap[dk]
			if !exists {
				dd = &DimHourlyDelta{Key: dk, Bitmap: roaring.New()}
				dimMap[dk] = dd
			}
			dd.Bitmap.Add(seq)
			if isPV {
				dd.Pageviews++
			} else {
				dd.Events++
			}
		}

		addDim(DimBrowser, ev.Browser)
		addDim(DimOS, ev.OS)
		addDim(DimDevice, ev.Device)
		addDim(DimCountry, ev.Country)
		addDim(DimRegion, ev.Region)
		addDim(DimCity, ev.City)
		addDim(DimReferrerDomain, ev.ReferrerDomain)
		addDim(DimURLPath, ev.URLPath)
		addDim(DimUTMSource, ev.UTMSource)
		addDim(DimEventName, ev.EventName)

		v, ok := visitMap[ev.VisitID]
		if !ok {
			pv := int32(0)
			if isPV {
				pv = 1
			}
			visitMap[ev.VisitID] = &VisitDelta{
				WebsiteID:      ev.WebsiteID,
				VisitID:        ev.VisitID,
				SessionSeq:     ev.SessionSeq,
				StartedAt:      utcHr,
				FirstEventAt:   evUTC,
				EndedAt:        evUTC,
				LocalDay:       localDayDate,
				ReportLocation: loc,
				Pageviews:      pv,
				EntryPath:      ev.URLPath,
				ExitPath:       ev.URLPath,
			}
		} else {
			if isPV {
				v.Pageviews++
			}
			if evUTC.Before(v.FirstEventAt) {
				v.FirstEventAt = evUTC
				v.LocalDay = localDayDate
				v.StartedAt = utcHr
				v.EntryPath = ev.URLPath
			}
			if evUTC.After(v.EndedAt) {
				v.EndedAt = evUTC
				v.ExitPath = ev.URLPath
			}
		}
	}

	out := AggregatedBatch{
		SiteTZDaily: make([]SiteTZDailyDelta, 0, len(dailyMap)),
		UTCHourly:   make([]UTCHourlyDelta, 0, len(hourlyMap)),
		DimHourly:   make([]DimHourlyDelta, 0, len(dimMap)),
		Visits:      make([]VisitDelta, 0, len(visitMap)),
	}
	for _, d := range dailyMap {
		d.Bitmap.RunOptimize()
		out.SiteTZDaily = append(out.SiteTZDaily, *d)
	}
	for _, h := range hourlyMap {
		h.Bitmap.RunOptimize()
		out.UTCHourly = append(out.UTCHourly, *h)
	}
	for _, dd := range dimMap {
		dd.Bitmap.RunOptimize()
		out.DimHourly = append(out.DimHourly, *dd)
	}
	for _, v := range visitMap {
		out.Visits = append(out.Visits, *v)
	}
	return out, nil
}

// AccumulateVisitChange 将访次归入首事件所在日。较早事件后到且跨过午夜时，
// 先从原日期撤回旧状态，再把合并后的完整状态计入新日期。
func AccumulateVisitChange(days map[string]DailyVisitStatsDelta, prev *VisitState, v VisitDelta) {
	if v.LocalDay.IsZero() {
		return
	}
	add := func(day string, d DailyVisitStatsDelta) {
		acc := days[day]
		acc.Visits += d.Visits
		acc.Bounces += d.Bounces
		acc.TotalDurationSec += d.TotalDurationSec
		days[day] = acc
	}
	day := v.LocalDay.Format(time.DateOnly)
	diff := ComputeVisitTransitionDelta(prev, v)
	if prev != nil && v.ReportLocation != nil {
		original := prev.FirstEventAt.In(v.ReportLocation).Format(time.DateOnly)
		if !v.FirstEventAt.Before(prev.FirstEventAt) {
			day = original
		} else if original != day {
			old := ComputeVisitTransitionDelta(nil, VisitDelta{
				FirstEventAt: prev.FirstEventAt, EndedAt: prev.EndedAt, Pageviews: prev.Pageviews,
			})
			add(original, DailyVisitStatsDelta{Visits: -old.Visits, Bounces: -old.Bounces, TotalDurationSec: -old.TotalDurationSec})
			add(day, old)
		}
	}
	add(day, diff)
}

// ApplyVisitChanges 允许一次迟到的事件同时修正本批没有浏览事件的相邻日期。
func (b *AggregatedBatch) ApplyVisitChanges(zone string, changes map[string]DailyVisitStatsDelta) error {
	for i := range b.SiteTZDaily {
		d := &b.SiteTZDaily[i]
		key := d.LocalDay.Format(time.DateOnly)
		v := changes[key]
		d.Visits, d.Bounces, d.TotalDurationSec = v.Visits, v.Bounces, v.TotalDurationSec
		delete(changes, key)
	}
	for key, v := range changes {
		day, err := time.Parse(time.DateOnly, key)
		if err != nil {
			return err
		}
		b.SiteTZDaily = append(b.SiteTZDaily, SiteTZDailyDelta{
			LocalDay: day, ReportTimezone: zone, Bitmap: roaring.New(),
			Visits: v.Visits, Bounces: v.Bounces, TotalDurationSec: v.TotalDurationSec,
		})
	}
	return nil
}
