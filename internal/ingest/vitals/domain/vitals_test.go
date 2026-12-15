package domain

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClassifyRatingThresholds(t *testing.T) {
	cases := []struct {
		metric string
		val    float64
		want   string
	}{
		{"lcp", 2500, "good"},
		{"LCP", 3200, "needs-improvement"},
		{"LCP", 4500, "poor"},
		{"INP", 180, "good"},
		{"INP", 350, "needs-improvement"},
		{"INP", 620, "poor"},
		{"CLS", 0.08, "good"},
		{"CLS", 0.18, "needs-improvement"},
		{"CLS", 0.35, "poor"},
		{"FCP", 1500, "good"},
		{"FCP", 2200, "needs-improvement"},
		{"FCP", 3500, "poor"},
		{"TTFB", 500, "good"},
		{"TTFB", 1200, "needs-improvement"},
		{"TTFB", 2100, "poor"},
	}

	for _, tc := range cases {
		_, got, err := ClassifyRating(tc.metric, tc.val)
		if err != nil {
			t.Fatalf("metric=%s val=%v unexpected err: %v", tc.metric, tc.val, err)
		}
		if got != tc.want {
			t.Fatalf("metric=%s val=%v want=%s got=%s", tc.metric, tc.val, tc.want, got)
		}
	}
}

func TestClassifyRatingRejectsInvalidInputs(t *testing.T) {
	if _, _, err := ClassifyRating("FID", 50); err == nil {
		t.Fatalf("expected unsupported metric to fail")
	}
	if _, _, err := ClassifyRating("LCP", -1); err == nil {
		t.Fatalf("expected negative metric value to fail")
	}
	if _, _, err := ClassifyRating("LCP", math.NaN()); err == nil {
		t.Fatalf("expected NaN metric value to fail")
	}
	if _, _, err := ClassifyRating("CLS", 150); err == nil {
		t.Fatalf("expected out-of-range CLS to fail")
	}
}

func TestBuildVitalRecordNormalizesURLAndWindow(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	rec, err := BuildVitalRecord(VitalInput{
		WebsiteID:   uuid.New(),
		URLPath:     "https://example.com/pricing?plan=pro#hero",
		MetricName:  "lcp",
		MetricValue: 1920,
		CreatedAt:   now.Add(-90 * 24 * time.Hour),
	}, now)
	if err != nil {
		t.Fatalf("build vital record: %v", err)
	}
	if rec.URLPath != "/pricing" || rec.MetricName != "LCP" || rec.Rating != "good" {
		t.Fatalf("unexpected normalized record: %+v", rec)
	}
	if rec.ID.Version() != 7 || rec.SessionID.Version() != 7 {
		t.Fatalf("expected UUID v7 vital record/session IDs, got id=v%d sess=v%d", rec.ID.Version(), rec.SessionID.Version())
	}
	if !rec.CreatedAt.Equal(now) {
		t.Fatalf("expected out-of-window timestamp clamped to now, got %v", rec.CreatedAt)
	}
}
