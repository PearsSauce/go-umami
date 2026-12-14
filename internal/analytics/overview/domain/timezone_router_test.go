package domain

import (
	"testing"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
)

func TestRouteExactUVQueryThreeTimezonesAndGuardrails(t *testing.T) {
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	end30d := start.Add(30 * 24 * time.Hour)
	end120d := start.Add(120 * 24 * time.Hour)

	cases := []struct {
		name string
		spec ExactUVQuerySpec
		want QueryRoute
	}{
		{
			name: "Asia/Shanghai matches site report timezone",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "Asia/Shanghai",
				Start:              start,
				End:                end120d,
				SessionDimCount:    3,
				EventEqualDimCount: 1,
			},
			want: RouteSiteTZBitmap,
		},
		{
			name: "America/New_York across DST spring-forward uses UTC hourly splice",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "America/New_York",
				Start:              start,
				End:                end30d,
				SessionDimCount:    1,
			},
			want: RouteUTCHourlySplice,
		},
		{
			name: "Cross integer TZ >90d with filter falls back to Hypercore",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "America/New_York",
				Start:              start,
				End:                end120d,
				SessionDimCount:    1,
			},
			want: RouteHypercoreExact,
		},
		{
			name: "Asia/Kolkata (+05:30) non-integer offset always falls back to Hypercore",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "Asia/Kolkata",
				Start:              start,
				End:                end30d,
			},
			want: RouteHypercoreExact,
		},
		{
			name: "Two event dimensions AND forbids bitmap intersection",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "Asia/Shanghai",
				Start:              start,
				End:                end30d,
				EventEqualDimCount: 2,
			},
			want: RouteHypercoreExact,
		},
		{
			name: "Regex filter forbids bitmap",
			spec: ExactUVQuerySpec{
				SiteReportTimezone: "Asia/Shanghai",
				ViewerTimezone:     "Asia/Shanghai",
				Start:              start,
				End:                end30d,
				HasFuzzyOrRegex:    true,
			},
			want: RouteHypercoreExact,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RouteExactUVQuery(tc.spec)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got route %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComputeWindowRetentionExactSetEquivalence(t *testing.T) {
	// Day0: {1,2,3}, Day1: {2,3,4}, Day2: {1,4,5}
	// Cohort(Day0) = {1,2,3} -> k=0:3, k=1:2 ({2,3}), k=2:1 ({1})
	// Cohort(Day1) = {4}     -> k=0:1, k=1:1 ({4})
	// Cohort(Day2) = {5}     -> k=0:1
	d0 := roaring.BitmapOf(1, 2, 3)
	d1 := roaring.BitmapOf(2, 3, 4)
	d2 := roaring.BitmapOf(1, 4, 5)

	rows := ComputeWindowRetention([]string{"2026-03-07", "2026-03-08", "2026-03-09"}, []*roaring.Bitmap{d0, d1, d2})
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	if rows[0].CohortSize != 3 || rows[0].Cells[1].Retained != 2 || rows[0].Cells[2].Retained != 1 {
		t.Fatalf("unexpected day0 retention: %+v", rows[0])
	}
	if rows[1].CohortSize != 1 || rows[1].Cells[1].Retained != 1 {
		t.Fatalf("unexpected day1 retention: %+v", rows[1])
	}
	if rows[2].CohortSize != 1 || rows[2].Cells[0].Retained != 1 {
		t.Fatalf("unexpected day2 retention: %+v", rows[2])
	}
}
