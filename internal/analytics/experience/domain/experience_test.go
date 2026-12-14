package domain_test

import (
	"testing"

	"github.com/google/uuid"

	"umami-go/internal/analytics/experience/domain"
)

func TestVerifyObjectPrefixEnforcesSiteIsolation(t *testing.T) {
	siteA := uuid.New()
	siteB := uuid.New()

	if err := domain.VerifyObjectPrefix("replay", siteA, "replays/raw/"+siteA.String()+"/2026-03-08/p1.pack"); err != nil {
		t.Fatalf("expected valid replay prefix to pass: %v", err)
	}
	if err := domain.VerifyObjectPrefix("replay", siteA, "replays/raw/"+siteB.String()+"/2026-03-08/p1.pack"); err == nil {
		t.Fatal("cross-site replay object key must be rejected")
	}
	if err := domain.VerifyObjectPrefix("replay", siteA, "replays/raw/"+siteA.String()+"/../"+siteB.String()+"/p1.pack"); err == nil {
		t.Fatal("path traversal replay object key must be rejected")
	}
	if err := domain.VerifyObjectPrefix("snapshot", siteA, "heatmaps/snapshots/"+siteA.String()+"/2026-03-08/s1.html.gz"); err != nil {
		t.Fatalf("expected valid snapshot prefix to pass: %v", err)
	}
	if err := domain.VerifyObjectPrefix("snapshot", siteA, "replays/raw/"+siteA.String()+"/2026-03-08/p1.pack"); err == nil {
		t.Fatal("mismatched object category must be rejected")
	}
}

func TestClassifyVitalRatingAndIssueStatus(t *testing.T) {
	if got := domain.ClassifyVitalRating("LCP", 2100); got != "good" {
		t.Fatalf("expected LCP 2100 good, got %s", got)
	}
	if got := domain.ClassifyVitalRating("INP", 520); got != "poor" {
		t.Fatalf("expected INP 520 poor, got %s", got)
	}
	if got := domain.ClassifyVitalRating("CLS", 0.18); got != "needs-improvement" {
		t.Fatalf("expected CLS 0.18 needs-improvement, got %s", got)
	}
	if _, err := domain.ValidateIssueStatus("resolved"); err != nil {
		t.Fatalf("expected resolved status valid: %v", err)
	}
	if _, err := domain.ValidateIssueStatus("archive"); err == nil {
		t.Fatal("expected unsupported status to fail")
	}
}
