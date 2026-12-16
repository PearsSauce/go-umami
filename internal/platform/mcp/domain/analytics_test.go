package domain

import (
	"testing"
	"time"
)

func TestResolveTimeRange(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) // 20:00 Asia/Shanghai

	t.Run("default 7d aligns to local midnight", func(t *testing.T) {
		w, err := ResolveTimeRange("", "", "", "Asia/Shanghai", now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if w.RangeLabel != "7d" || !w.HasPrevious || w.AllTime {
			t.Fatalf("unexpected window metadata: %+v", w)
		}
		if w.End.Sub(w.Start) != 7*24*time.Hour {
			t.Fatalf("expected 7d span, got %v", w.End.Sub(w.Start))
		}
		if !w.PrevEnd.Equal(w.Start) || w.PrevEnd.Sub(w.PrevStart) != 7*24*time.Hour {
			t.Fatalf("unexpected previous span: %+v", w)
		}
	})

	t.Run("custom inclusive date range", func(t *testing.T) {
		w, err := ResolveTimeRange("", "2026-12-01", "2026-12-10", "UTC", now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if w.End.Sub(w.Start) != 10*24*time.Hour {
			t.Fatalf("expected 10d inclusive span, got %v", w.End.Sub(w.Start))
		}
		if w.RangeLabel != "2026-12-01..2026-12-10" {
			t.Fatalf("unexpected label: %s", w.RangeLabel)
		}
	})

	t.Run("all time disables previous comparison", func(t *testing.T) {
		w, err := ResolveTimeRange("all", "", "", "UTC", now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !w.AllTime || w.HasPrevious {
			t.Fatalf("expected AllTime=true and HasPrevious=false, got %+v", w)
		}
	})

	t.Run("invalid custom range rejected", func(t *testing.T) {
		if _, err := ResolveTimeRange("", "2026-12-10", "2026-12-01", "UTC", now); err == nil {
			t.Fatal("expected error for reversed dates")
		}
		if _, err := ResolveTimeRange("100y", "", "", "UTC", now); err == nil {
			t.Fatal("expected error for unknown range")
		}
	})
}

func TestComputeAndCompareKPIs(t *testing.T) {
	curr := ComputeKPIs(300, 100, 150, 40, 45, 9000)
	if curr.BounceRatePct != 30 {
		t.Fatalf("expected bounce rate 30, got %.2f", curr.BounceRatePct)
	}
	if curr.AvgVisitDurationSec != 60 {
		t.Fatalf("expected avg duration 60, got %.2f", curr.AvgVisitDurationSec)
	}
	if curr.PagesPerVisit != 2 || curr.PagesPerVisitor != 3 {
		t.Fatalf("unexpected pages ratios: %+v", curr)
	}

	prev := ComputeKPIs(200, 80, 100, 0, 50, 5000)
	cmp := CompareKPIs(curr, prev)
	if cmp.Pageviews.Delta != 100 || cmp.Pageviews.DeltaPct == nil || *cmp.Pageviews.DeltaPct != 50 {
		t.Fatalf("unexpected pageviews comparison: %+v", cmp.Pageviews)
	}
	if cmp.Events.DeltaPct != nil {
		t.Fatalf("expected nil delta_pct when previous=0 and current>0, got %v", *cmp.Events.DeltaPct)
	}
}

func TestDetectAnomalyDays(t *testing.T) {
	series := []TimeSeriesPoint{
		{Date: "2026-12-01", Pageviews: 100, Visitors: 50},
		{Date: "2026-12-02", Pageviews: 105, Visitors: 52},
		{Date: "2026-12-03", Pageviews: 98, Visitors: 49},
		{Date: "2026-12-04", Pageviews: 260, Visitors: 130},
		{Date: "2026-12-05", Pageviews: 40, Visitors: 20},
	}
	anomalies := DetectAnomalyDays(series)
	if len(anomalies) != 2 {
		t.Fatalf("expected 2 anomaly days, got %d (%+v)", len(anomalies), anomalies)
	}
	if anomalies[0].Date != "2026-12-04" || anomalies[0].Direction != "spike" {
		t.Fatalf("expected top anomaly spike on 2026-12-04, got %+v", anomalies[0])
	}
	if anomalies[1].Date != "2026-12-05" || anomalies[1].Direction != "drop" {
		t.Fatalf("expected second anomaly drop on 2026-12-05, got %+v", anomalies[1])
	}
}

func TestSanitizeExternalTextAndDimensions(t *testing.T) {
	dirty := "hello\x00\x07\n\tworld   from\x1b[31m site"
	got := SanitizeExternalText(dirty, 18)
	if got != "hello world from[…" {
		t.Fatalf("unexpected sanitized output: %q", got)
	}
	col, err := NormalizeDimension("referrer")
	if err != nil || col != "referrer_domain" {
		t.Fatalf("expected referrer_domain, got %q (err=%v)", col, err)
	}
	if _, err := NormalizeDimension("password_hash"); err == nil {
		t.Fatal("expected unsupported dimension error")
	}
}
