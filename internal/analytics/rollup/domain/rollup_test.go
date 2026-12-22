package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAggregateEventsRespectsSiteTimezone(t *testing.T) {
	siteID := uuid.New()
	v1 := uuid.New()
	// 2026-03-08 16:30 UTC == 2026-03-09 00:30 Asia/Shanghai（跨 UTC 日期边界）。
	ts := time.Date(2026, 3, 8, 16, 30, 0, 0, time.UTC)
	events := []SourceEvent{
		{
			EventID:    uuid.New(),
			WebsiteID:  siteID,
			SessionSeq: 101,
			VisitID:    v1,
			EventType:  1,
			URLPath:    "/pricing",
			Browser:    "chrome",
			UTMSource:  "github",
			CreatedAt:  ts,
		},
	}

	aggSH, err := AggregateEvents("Asia/Shanghai", events)
	if err != nil {
		t.Fatalf("aggregate Shanghai failed: %v", err)
	}
	if len(aggSH.SiteTZDaily) != 1 || aggSH.SiteTZDaily[0].LocalDay.Format("2006-01-02") != "2026-03-09" {
		t.Fatalf("expected Asia/Shanghai local_day 2026-03-09, got %+v", aggSH.SiteTZDaily)
	}
	if len(aggSH.UTCHourly) != 1 || aggSH.UTCHourly[0].UTCHour.Format(time.RFC3339) != "2026-03-08T16:00:00Z" {
		t.Fatalf("unexpected UTC hourly bucket: %+v", aggSH.UTCHourly)
	}

	for _, zone := range []string{"Asia/Kolkata", "Asia/Kathmandu", "Australia/Lord_Howe", "America/New_York"} {
		t.Run(zone, func(t *testing.T) {
			loc, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			midnight := time.Date(2026, 3, 9, 0, 0, 0, 0, loc)
			early, late := events[0], events[0]
			early.CreatedAt = midnight.Add(-time.Minute)
			late.CreatedAt = midnight.Add(time.Minute)
			late.EventID = uuid.New()
			agg, err := AggregateEvents(zone, []SourceEvent{late, early})
			if err != nil {
				t.Fatal(err)
			}
			if len(agg.SiteTZDaily) != 2 {
				t.Fatalf("expected 2 daily buckets, got %d", len(agg.SiteTZDaily))
			}
			for _, d := range agg.SiteTZDaily {
				if d.Pageviews != 1 || !d.Bitmap.Contains(101) {
					t.Fatalf("bad daily bucket: %+v", d)
				}
			}
			if len(agg.Visits) != 1 || agg.Visits[0].LocalDay.Format("2006-01-02") != "2026-03-08" {
				t.Fatalf("visit must follow its first event: %+v", agg.Visits)
			}
		})
	}
}

func TestComputeVisitTransitionDeltaAcrossBatches(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(42 * time.Second)
	t2 := t0.Add(60 * time.Second)

	// 批次 1：新访次单 PV，记为 1 次访问、1 次跳出、0 秒停留。
	d1 := ComputeVisitTransitionDelta(nil, VisitDelta{
		FirstEventAt: t0,
		EndedAt:      t0,
		Pageviews:    1,
	})
	if d1.Visits != 1 || d1.Bounces != 1 || d1.TotalDurationSec != 0 {
		t.Fatalf("unexpected batch 1 delta: %+v", d1)
	}

	// 批次 2：同一访次 42 秒后追加第 2 个 PV，跳出翻转 -1，停留增加 +42s。
	state1 := &VisitState{FirstEventAt: t0, EndedAt: t0, Pageviews: 1}
	d2 := ComputeVisitTransitionDelta(state1, VisitDelta{
		FirstEventAt: t1,
		EndedAt:      t1,
		Pageviews:    1,
	})
	if d2.Visits != 0 || d2.Bounces != -1 || d2.TotalDurationSec != 42 {
		t.Fatalf("unexpected batch 2 delta: %+v", d2)
	}

	// 批次 3：同一访次 60 秒处追加自定义事件（PV=0），停留再增 +18s，跳出不变。
	state2 := &VisitState{FirstEventAt: t0, EndedAt: t1, Pageviews: 2}
	d3 := ComputeVisitTransitionDelta(state2, VisitDelta{
		FirstEventAt: t2,
		EndedAt:      t2,
		Pageviews:    0,
	})
	if d3.Visits != 0 || d3.Bounces != 0 || d3.TotalDurationSec != 18 {
		t.Fatalf("unexpected batch 3 delta: %+v", d3)
	}

	// 汇总核对：累计 Visits=1, Bounces=0, TotalDurationSec=60。
	if d1.Visits+d2.Visits+d3.Visits != 1 ||
		d1.Bounces+d2.Bounces+d3.Bounces != 0 ||
		d1.TotalDurationSec+d2.TotalDurationSec+d3.TotalDurationSec != 60 {
		t.Fatalf("cumulative mismatch across batches: d1=%+v d2=%+v d3=%+v", d1, d2, d3)
	}

	// 乱序到达更早事件：向前扩展 FirstEventAt 时停留秒数应精确递增。
	earlier := t0.Add(-15 * time.Second)
	d4 := ComputeVisitTransitionDelta(&VisitState{FirstEventAt: t0, EndedAt: t2, Pageviews: 2}, VisitDelta{
		FirstEventAt: earlier,
		EndedAt:      earlier,
		Pageviews:    1,
	})
	if d4.Visits != 0 || d4.Bounces != 0 || d4.TotalDurationSec != 15 {
		t.Fatalf("unexpected out-of-order delta: %+v", d4)
	}
}

func TestDimHourlyCardinalityLimit(t *testing.T) {
	if DimHourlyCardinalityLimit(DimURLPath) <= 0 ||
		DimHourlyCardinalityLimit(DimReferrerDomain) <= 0 ||
		DimHourlyCardinalityLimit(DimCity) <= 0 ||
		DimHourlyCardinalityLimit(DimRegion) <= 0 ||
		DimHourlyCardinalityLimit(DimUTMSource) <= 0 ||
		DimHourlyCardinalityLimit(DimEventName) <= 0 {
		t.Fatalf("expected positive hourly cardinality cap for high-cardinality dimensions")
	}
	if DimHourlyCardinalityLimit(DimBrowser) != 0 ||
		DimHourlyCardinalityLimit(DimOS) != 0 ||
		DimHourlyCardinalityLimit(DimDevice) != 0 ||
		DimHourlyCardinalityLimit(DimCountry) != 0 {
		t.Fatalf("expected unlimited (0) cap for low-cardinality dimensions")
	}
}
