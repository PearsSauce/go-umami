package domain

import (
	"testing"
	"time"
)

func TestRetentionCalendarBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, site, viewer, start, end string
		want                           RetentionRoute
	}{
		{"site offset", "Asia/Kathmandu", "", "2026-03-07T18:15:00Z", "2026-03-08T18:15:00Z", RetentionRouteSiteTZBitmap},
		{"partial start", "UTC", "UTC", "2026-03-08T09:00:00.000001Z", "2026-03-08T10:00:00Z", RetentionRouteHypercoreExact},
		{"partial end", "UTC", "UTC", "2026-03-08T09:00:00Z", "2026-03-08T10:00:00.000001Z", RetentionRouteHypercoreExact},
		{"fractional offset inside window", "UTC", "Australia/Lord_Howe", "2026-01-01T00:00:00Z", "2026-12-01T00:00:00Z", RetentionRouteHypercoreExact},
		{"skipped midnight", "America/Santiago", "", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z", RetentionRouteSiteTZBitmap},
		{"first midnight", "America/Havana", "", "2024-11-03T04:00:00Z", "2024-11-04T05:00:00Z", RetentionRouteSiteTZBitmap},
		{"repeated midnight", "America/Havana", "", "2024-11-03T05:00:00Z", "2024-11-04T05:00:00Z", RetentionRouteUTCHourlySplice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, err := time.Parse(time.RFC3339Nano, tc.start)
			if err != nil {
				t.Fatal(err)
			}
			end, err := time.Parse(time.RFC3339Nano, tc.end)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := DecideRetentionRoute(tc.site, tc.viewer, start, end)
			if err != nil || got != tc.want {
				t.Fatalf("route=%s err=%v, want %s", got, err, tc.want)
			}
		})
	}
}

func TestRetentionCoverageBoundaries(t *testing.T) {
	start := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	firstHour := start.Add(9 * time.Hour)
	firstEvent := firstHour.Add(time.Minute)
	earlierDay := start.AddDate(0, 0, -1)
	var b RetentionBounds
	check := func(name string, preferred, want RetentionRoute, gap, merge bool) {
		t.Helper()
		got := ResolveRetentionCoverage(preferred, b, "UTC", time.UTC, start, end)
		if got.Route != want || got.HistoryGap != gap || got.MergePending != merge {
			t.Errorf("%s: got %+v, want route %s, gap=%t merge=%t", name, got, want, gap, merge)
		}
	}
	const day, hour, raw = RetentionRouteSiteTZBitmap, RetentionRouteUTCHourlySplice, RetentionRouteHypercoreExact
	b.EarliestHourlyAt = &firstHour
	b.EarliestEventAt = &firstEvent
	check("no traffic before first event", raw, raw, false, false)
	b.EarliestDailyDay = &earlierDay
	check("legacy daily evidence", raw, raw, true, false)
	check("legacy incomplete hours", hour, raw, true, false)
	b.DetailCompleteSince = &end
	b.EarliestDailyDay = &start
	check("known cleanup with empty leading hours", hour, hour, false, false)
	b.PendingBatches = true
	check("merge pending with retained days", day, day, false, true)
	b.TimezoneChanged = true
	check("mismatched days with retained hours", day, hour, false, true)
	b.HourlyCompleteSince = &firstHour
	check("mismatched days and missing hours", day, raw, true, false)
	b.TimezoneChanged = false
	b.ArchiveFirstDay = &earlierDay
	b.ArchivedBeforeDay = &start
	check("archive ends at inclusive start", day, day, false, true)
	b.ArchivedBeforeDay = &end
	check("archive overlaps query", day, raw, true, false)
	b.DetailCompleteSince = &start
	check("raw coverage begins exactly at start", day, raw, false, false)
}
