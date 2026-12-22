package domain

import (
	"testing"
	"time"
)

func TestSiteDailyRouteUsesLocalMidnights(t *testing.T) {
	for _, zone := range []string{"Asia/Kolkata", "Asia/Kathmandu", "America/New_York", "Australia/Lord_Howe"} {
		t.Run(zone, func(t *testing.T) {
			loc, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 3, 8, 0, 0, 0, 0, loc)
			end := start.AddDate(0, 0, 1)
			in := OverviewRouteInput{
				SiteReportTimezone: zone, ViewerTimezone: zone,
				Start: start.UTC(), End: end.UTC(), Coverage: SiteDataCoverage{DetailCoverage: "full"},
			}
			checkRoute(t, in, RouteSiteTZBitmap)
			in.Start = in.Start.Add(time.Minute)
			checkRoute(t, in, RouteHypercoreExact)
			in.Start = start.UTC()
			in.End = in.End.Add(-time.Minute)
			checkRoute(t, in, RouteHypercoreExact)
			in.End = end.UTC()
			in.Filters = []FilterClause{{Column: "city", Op: OpEq, Value: "x"}}
			in.SessionDimCount = 1
			_, offset := start.Zone()
			if offset%3600 != 0 {
				checkRoute(t, in, RouteHypercoreExact)
			}
		})
	}
}

func checkRoute(t *testing.T, in OverviewRouteInput, want QueryRoute) {
	t.Helper()
	got, err := ResolveOverviewRoute(in)
	if err != nil || got.Route != want {
		t.Errorf("window [%s, %s), filters=%v: got %+v, %v, want %s", in.Start, in.End, in.Filters, got, err, want)
	}
}

func TestDailyBackfillUsesRawEventsUntilComplete(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	remaining := start.Add(2 * time.Hour)
	in := OverviewRouteInput{
		SiteReportTimezone: loc.String(), ViewerTimezone: loc.String(),
		Start: start.UTC(), End: end.UTC(),
		Bounds: SiteDataBounds{DailyBackfillPending: true, HistoryGap: true, EarliestEventAt: &remaining},
	}
	in.Coverage = EvaluateDataCoverage(in.Bounds, loc.String(), start, end, false)
	if in.Coverage.DetailCoverage != "partial" || !in.Coverage.HasArchivedHistory || !in.Coverage.HistoryGap {
		t.Fatalf("missing history: %+v", in.Coverage)
	}
	checkRoute(t, in, RouteHypercoreExact)
	in.Bounds.DailyBackfillPending = false
	checkRoute(t, in, RouteSiteTZBitmap)
	in.Start = in.Start.Add(time.Minute)
	checkRoute(t, in, RouteHypercoreExact)
}

func TestLegacyHourlyEvidenceRespectsSparseTraffic(t *testing.T) {
	event := time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC)
	hour := event.Truncate(time.Hour)
	bounds := SiteDataBounds{EarliestEventAt: &event, EarliestHourlyAt: &hour, DailyBackfillPending: true}
	if got := EvaluateDataCoverage(bounds, "UTC", time.Time{}, time.Time{}, true); got.DetailCoverage != "full" || got.HistoryGap {
		t.Fatalf("first hour starts before the first event: %+v", got)
	}
	older := hour.Add(-time.Hour)
	bounds.EarliestHourlyAt = &older
	if got := EvaluateDataCoverage(bounds, "UTC", time.Time{}, time.Time{}, true); got.DetailCoverage != "partial" || !got.HistoryGap {
		t.Fatalf("missing events before backfill: %+v", got)
	}
	if got := EvaluateDataCoverage(bounds, "UTC", event, event.Add(time.Hour), false); got.DetailCoverage != "full" || got.HistoryGap {
		t.Fatalf("recent window excludes unrecoverable history: %+v", got)
	}
}

func TestArchiveCannotExpandUnalignedRangeToWholeDays(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	in := OverviewRouteInput{
		SiteReportTimezone: "UTC", ViewerTimezone: "Asia/Kathmandu",
		Start: start, End: start.AddDate(0, 0, 1),
		Coverage: SiteDataCoverage{DetailCoverage: "partial", HasArchivedHistory: true},
	}
	checkRoute(t, in, RouteHypercoreExact)
	in.ViewerTimezone = "Asia/Shanghai"
	in.Start = start.Add(time.Minute)
	checkRoute(t, in, RouteHypercoreExact)
}

func TestHalfHourTransitionBetweenWholeHourOffsets(t *testing.T) {
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	in := OverviewRouteInput{
		SiteReportTimezone: "UTC", ViewerTimezone: "Australia/Lord_Howe",
		Start: start, End: start.AddDate(2, 0, 0),
		Coverage: SiteDataCoverage{DetailCoverage: "full"},
	}
	checkRoute(t, in, RouteHypercoreExact)
}
