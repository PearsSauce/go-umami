package domain_test

import (
	"testing"

	"umami-go/internal/analytics/experience/domain"
)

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
