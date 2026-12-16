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

func TestEvaluateDataCoverageBoundaries(t *testing.T) {
	day2024 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	day2025 := time.Date(2025, 12, 16, 0, 0, 0, 0, time.UTC)
	ev2025 := time.Date(2025, 12, 16, 2, 0, 0, 0, time.UTC)
	ev2026 := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)
	day2026 := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

	// 1. 新站点未清理任何历史：coverage=full，无归档标记。
	covFresh := EvaluateDataCoverage(SiteDataBounds{
		EarliestDailyDay: &day2026,
		EarliestEventAt:  &ev2026,
	}, "Asia/Shanghai", ev2026, ev2026.Add(48*time.Hour), false)
	if covFresh.DetailCoverage != "full" || covFresh.HasArchivedHistory {
		t.Fatalf("expected full coverage for fresh site, got %+v", covFresh)
	}

	// 2. 存在已清理明细的历史站点（汇总自 2024-01-01，明细自 2025-12-16 起）。
	archivedBounds := SiteDataBounds{
		ArchiveFirstDay:   &day2024,
		ArchivedBeforeDay: &day2025,
		EarliestDailyDay:  &day2025,
		EarliestEventAt:   &ev2025,
	}
	// 2a. 查近期窗口 -> full
	covRecent := EvaluateDataCoverage(archivedBounds, "Asia/Shanghai",
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), false)
	if covRecent.DetailCoverage != "full" || !covRecent.HasArchivedHistory || covRecent.SummarySince != "2024-01-01" {
		t.Fatalf("expected full coverage for recent window, got %+v", covRecent)
	}
	// 2b. 查跨边界窗口 -> partial
	covPartial := EvaluateDataCoverage(archivedBounds, "Asia/Shanghai",
		time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), false)
	if covPartial.DetailCoverage != "partial" || covPartial.DetailAvailableSince == nil {
		t.Fatalf("expected partial coverage across cutoff, got %+v", covPartial)
	}
	// 2c. 查纯归档历史窗口 -> summary_only
	covSummaryOnly := EvaluateDataCoverage(archivedBounds, "Asia/Shanghai",
		time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC), false)
	if covSummaryOnly.DetailCoverage != "summary_only" {
		t.Fatalf("expected summary_only coverage for archived range, got %+v", covSummaryOnly)
	}
	// 2d. 全部明细已清理、仅剩汇总 -> summary_only
	covNoRaw := EvaluateDataCoverage(SiteDataBounds{
		ArchiveFirstDay:   &day2024,
		ArchivedBeforeDay: &day2025,
	}, "Asia/Shanghai", time.Time{}, time.Time{}, true)
	if covNoRaw.DetailCoverage != "summary_only" || covNoRaw.DetailAvailableSince != nil {
		t.Fatalf("expected summary_only when no raw events remain, got %+v", covNoRaw)
	}
}
