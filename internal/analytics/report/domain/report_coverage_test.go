package domain_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"umami-go/internal/analytics/report/domain"
)

func TestAttributionCoveragePerConversion(t *testing.T) {
	cutoff := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	start := cutoff.Add(23 * time.Hour)
	goal := domain.FunnelStep{Type: domain.StepTypeEvent, Value: "sale"}
	events := []domain.AttributionEvent{
		{SessionSeq: 1, CreatedAt: cutoff.Add(-time.Minute), UTMSource: "partial"},
		{SessionSeq: 1, CreatedAt: start, EventType: 2, EventName: "sale"},
		{SessionSeq: 2, CreatedAt: cutoff, UTMSource: "email"},
		{SessionSeq: 2, CreatedAt: start, EventType: 2, EventName: "sale"},
		{SessionSeq: 3, CreatedAt: start.Add(time.Hour), EventType: 2, EventName: "sale"},
		{SessionSeq: 4, CreatedAt: start.Add(time.Hour), EventType: 2, EventName: "sale", UTMSource: "(unknown)"},
		{SessionSeq: 5, CreatedAt: cutoff, UTMSource: "ads"},
		{SessionSeq: 5, CreatedAt: start.Add(time.Hour), EventType: 2, EventName: "sale"},
		{SessionSeq: 5, CreatedAt: start.Add(2 * time.Hour), EventType: 2, EventName: "sale", UTMSource: "ignored"},
	}
	for _, model := range []domain.AttributionModel{domain.AttributionFirstTouch, domain.AttributionLastTouch} {
		got := domain.ComputeAttributionWithCoverage(uuid.New(), model, domain.ChannelUTMSource, goal, start, start.Add(24*time.Hour), 1, events, domain.ReportCoverage{Coverage: domain.CoverageFull, DetailAvailableSince: &cutoff})
		wantUnknown := int64(2)
		wantEmail := int64(0)
		if model == domain.AttributionLastTouch {
			wantUnknown = 1
			wantEmail = 1
		}
		if got.Coverage != "full" || got.LookbackCoverage != "history_gap" || got.TotalConversions != 5 || got.UnknownConversions != wantUnknown {
			t.Fatalf("unexpected result %+v", got)
		}
		counts := make(map[string]int64)
		for _, item := range got.Items {
			counts[item.SourceStatus+":"+item.Channel] += item.Conversions
			if item.Share != float64(item.Conversions)*20 {
				t.Fatalf("bad share %+v", item)
			}
		}
		if counts["unknown:(unknown)"] != wantUnknown || counts["direct:(direct)"] != 1 || counts["known:(unknown)"] != 1 || counts["known:ads"] != 1 || counts["known:email"] != wantEmail {
			t.Fatalf("%s: %v", model, counts)
		}
	}
}
