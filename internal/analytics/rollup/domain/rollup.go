package domain

import (
	"context"
	"fmt"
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

// WebsiteTimezoneReader 为消费方声明的跨域窄口，由 cmd/fx/adapters.go 绑定至 workspace.website。
type WebsiteTimezoneReader interface {
	GetReportTimezone(ctx context.Context, websiteID uuid.UUID) (string, error)
}

// SiteTZDailyDelta 表示单个站点自然日位图桶的增量。
type SiteTZDailyDelta struct {
	LocalDay       time.Time
	ReportTimezone string
	Bitmap         *roaring.Bitmap
	Pageviews      int64
	Events         int64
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

// DimHourlyDelta 表示维度小时位图桶增量。
type DimHourlyDelta struct {
	Key       DimHourlyKey
	Bitmap    *roaring.Bitmap
	Pageviews int64
}

// VisitDelta 表示单次访问摘要的增量汇总。
type VisitDelta struct {
	WebsiteID  uuid.UUID
	VisitID    uuid.UUID
	SessionSeq int32
	StartedAt  time.Time
	EndedAt    time.Time
	Pageviews  int32
	EntryPath  string
	ExitPath   string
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
	UpsertVisitSummaries(ctx context.Context, deltas []VisitDelta) error
}

// RollupPurger 定义按站点重置与按保留期清理汇总位图与访次摘要的事务内仓储窄口。
type RollupPurger interface {
	PurgeWebsiteRollups(ctx context.Context, websiteID uuid.UUID) (int64, error)
	PurgeExpiredRollups(ctx context.Context, cutoff time.Time) (int64, error)
}

// AggregateEvents 在领域层执行无 I/O 的全时区位图与访次增量汇总。
// 若站点主报表时区为非整点偏移（如 Asia/Kolkata +05:30），不生成主时区日位图，查询透明回落原表（总报告 §3.2）。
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

	buildSiteDaily := isWholeHourTimezone(loc, events[0].CreatedAt)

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

		if buildSiteDaily {
			localTs := ev.CreatedAt.In(loc)
			dayKey := localTs.Format("2006-01-02")
			d, ok := dailyMap[dayKey]
			if !ok {
				dayDate := time.Date(localTs.Year(), localTs.Month(), localTs.Day(), 0, 0, 0, 0, time.UTC)
				d = &SiteTZDailyDelta{
					LocalDay:       dayDate,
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
		}

		utcHr := ev.CreatedAt.UTC().Truncate(time.Hour)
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
				WebsiteID:  ev.WebsiteID,
				VisitID:    ev.VisitID,
				SessionSeq: ev.SessionSeq,
				StartedAt:  ev.CreatedAt.UTC().Truncate(time.Hour),
				EndedAt:    ev.CreatedAt.UTC(),
				Pageviews:  pv,
				EntryPath:  ev.URLPath,
				ExitPath:   ev.URLPath,
			}
		} else {
			if isPV {
				v.Pageviews++
			}
			if ev.CreatedAt.UTC().After(v.EndedAt) {
				v.EndedAt = ev.CreatedAt.UTC()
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

func isWholeHourTimezone(loc *time.Location, sample time.Time) bool {
	_, off1 := sample.In(loc).Zone()
	_, off2 := sample.Add(180 * 24 * time.Hour).In(loc).Zone()
	return off1%3600 == 0 && off2%3600 == 0
}
