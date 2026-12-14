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
