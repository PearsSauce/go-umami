package domain_test

import (
	"testing"
	"time"

	"github.com/RoaringBitmap/roaring/v2"
	"github.com/google/uuid"

	"umami-go/internal/analytics/report/domain"
)

func TestEvaluateFunnelExactWindowAndRepeatedStart(t *testing.T) {
	siteID := uuid.New()
	t0 := time.Date(2026, 3, 8, 10, 0, 0, 0, time.UTC)
	steps := []domain.FunnelStep{
		{Type: domain.StepTypePath, Value: "/"},
		{Type: domain.StepTypePath, Value: "/pricing"},
		{Type: domain.StepTypeEvent, Value: "cta_signup"},
	}

	events := []domain.FunnelEvent{
		// Visitor 1: 10:00 "/", 10:50 "/" (新首步), 11:05 "/pricing" (距 10:50 仅 15m), 11:15 "cta_signup" (距 10:50 为 25m <= 30m) -> 全通 3 步。
		{SessionSeq: 1, CreatedAt: t0, EventType: 1, URLPath: "/"},
		{SessionSeq: 1, CreatedAt: t0.Add(50 * time.Minute), EventType: 1, URLPath: "/"},
		{SessionSeq: 1, CreatedAt: t0.Add(65 * time.Minute), EventType: 1, URLPath: "/pricing"},
		{SessionSeq: 1, CreatedAt: t0.Add(75 * time.Minute), EventType: 2, EventName: "cta_signup"},
		// Visitor 2: 10:00 "/", 10:40 "/pricing" (超时 > 30m) -> 仅停留在第 1 步。
		{SessionSeq: 2, CreatedAt: t0, EventType: 1, URLPath: "/"},
		{SessionSeq: 2, CreatedAt: t0.Add(40 * time.Minute), EventType: 1, URLPath: "/pricing"},
		// Visitor 3: 10:00 "/", 10:10 "/pricing" (通过第 2 步，无第 3 步)。
		{SessionSeq: 3, CreatedAt: t0, EventType: 1, URLPath: "/"},
		{SessionSeq: 3, CreatedAt: t0.Add(10 * time.Minute), EventType: 1, URLPath: "/pricing"},
		// Visitor 4: 直接触发第 2 步，未先触发第 1 步 -> 不计入任何步骤。
		{SessionSeq: 4, CreatedAt: t0, EventType: 1, URLPath: "/pricing"},
	}

	res := domain.EvaluateFunnel(siteID, steps, 30*time.Minute, events)
	if len(res.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(res.Steps))
	}
	if res.Steps[0].Visitors != 3 || res.Steps[1].Visitors != 2 || res.Steps[2].Visitors != 1 {
		t.Fatalf("unexpected funnel counts: %+v", res.Steps)
	}
	if res.Steps[1].Dropoff != 1 || res.Steps[2].Dropoff != 1 {
		t.Fatalf("unexpected funnel dropoffs: %+v", res.Steps)
	}
}

func TestComputeExactRetentionWindowCohortExclusion(t *testing.T) {
	siteID := uuid.New()
	days := []string{"2026-03-08", "2026-03-09", "2026-03-10"}
	bm := map[string]*roaring.Bitmap{
		"2026-03-08": roaring.BitmapOf(1, 2, 3),    // Cohort(0) = {1,2,3}
		"2026-03-09": roaring.BitmapOf(2, 4, 5),    // Cohort(1) = {4,5} (排除已在 Day 0 出现过的 2)
		"2026-03-10": roaring.BitmapOf(1, 3, 4, 6), // Cohort(2) = {6}
	}

	res := domain.ComputeExactRetention(siteID, "Asia/Shanghai", domain.RetentionRouteSiteTZBitmap, days, bm, 7)
	if len(res.Rows) != 3 {
		t.Fatalf("expected 3 cohort rows, got %d", len(res.Rows))
	}
	// Day 0 cohort={1,2,3}: D+0=3, D+1=1({2}), D+2=2({1,3})
	r0 := res.Rows[0]
	if r0.CohortSize != 3 || r0.Retention[0].Visitors != 3 || r0.Retention[1].Visitors != 1 || r0.Retention[2].Visitors != 2 {
		t.Fatalf("unexpected day 0 retention: %+v", r0)
	}
	// Day 1 cohort={4,5}: D+0=2, D+1=1({4})
	r1 := res.Rows[1]
	if r1.CohortSize != 2 || r1.Retention[0].Visitors != 2 || r1.Retention[1].Visitors != 1 {
		t.Fatalf("unexpected day 1 retention: %+v", r1)
	}
	// Day 2 cohort={6}: D+0=1
	if res.Rows[2].CohortSize != 1 || res.Rows[2].Retention[0].Visitors != 1 {
		t.Fatalf("unexpected day 2 retention: %+v", res.Rows[2])
	}
}

func TestComputeAttributionFirstAndLastTouch(t *testing.T) {
	siteID := uuid.New()
	start := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	goal := domain.FunnelStep{Type: domain.StepTypeEvent, Value: "cta_signup"}

	events := []domain.AttributionEvent{
		// Visitor 1: 窗口前 5 天来自 github.com，窗口内最后来自 google.com，随后转化。
		{SessionSeq: 1, CreatedAt: start.Add(-5 * 24 * time.Hour), EventType: 1, URLPath: "/", ReferrerDomain: "github.com"},
		{SessionSeq: 1, CreatedAt: start.Add(2 * time.Hour), EventType: 1, URLPath: "/pricing", ReferrerDomain: "google.com"},
		{SessionSeq: 1, CreatedAt: start.Add(3 * time.Hour), EventType: 2, EventName: "cta_signup"},
		// Visitor 2: 无任何外部来源触点 -> (direct)。
		{SessionSeq: 2, CreatedAt: start.Add(4 * time.Hour), EventType: 1, URLPath: "/"},
		{SessionSeq: 2, CreatedAt: start.Add(5 * time.Hour), EventType: 2, EventName: "cta_signup"},
		// Visitor 3: 触点距转化超过回溯窗（40 天前）-> (direct)。
		{SessionSeq: 3, CreatedAt: start.Add(-40 * 24 * time.Hour), EventType: 1, URLPath: "/", ReferrerDomain: "stale.example"},
		{SessionSeq: 3, CreatedAt: start.Add(6 * time.Hour), EventType: 2, EventName: "cta_signup"},
	}

	first := domain.ComputeAttribution(siteID, domain.AttributionFirstTouch, domain.ChannelReferrer, goal, start, end, 30, events)
	if first.TotalConversions != 3 {
		t.Fatalf("expected 3 conversions, got %d", first.TotalConversions)
	}
	firstMap := map[string]int64{}
	for _, it := range first.Items {
		firstMap[it.Channel] = it.Conversions
	}
	if firstMap["github.com"] != 1 || firstMap["(direct)"] != 2 {
		t.Fatalf("unexpected first-touch distribution: %+v", first.Items)
	}

	last := domain.ComputeAttribution(siteID, domain.AttributionLastTouch, domain.ChannelReferrer, goal, start, end, 30, events)
	lastMap := map[string]int64{}
	for _, it := range last.Items {
		lastMap[it.Channel] = it.Conversions
	}
	if lastMap["google.com"] != 1 || lastMap["(direct)"] != 2 {
		t.Fatalf("unexpected last-touch distribution: %+v", last.Items)
	}
}
