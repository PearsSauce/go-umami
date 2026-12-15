package domain

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStackNormalizationProducesStableFingerprintAcrossBuilds(t *testing.T) {
	siteID := uuid.New()
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	recA, err := BuildErrorRecord(ErrorInput{
		WebsiteID: siteID,
		URLPath:   "https://app.example.com/checkout?order=9918273#pay",
		Name:      "TypeError",
		Message:   "Cannot read properties of undefined for user 550e8400-e29b-41d4-a716-446655440000 at 0x7ff012a (order 882193)",
		Stack: "TypeError: Cannot read\n" +
			"    at submitOrder (https://cdn.example.com/assets/checkout-a1b2c3d4.js?v=1:42:18)\n" +
			"    at onClick (https://cdn.example.com/assets/vendor.9f8e7d6c.mjs:1203:7)",
		Metadata: json.RawMessage(`{"step":"payment"}`),
	}, now)
	if err != nil {
		t.Fatalf("build record A: %v", err)
	}

	recB, err := BuildErrorRecord(ErrorInput{
		WebsiteID: siteID,
		URLPath:   "/checkout?order=11223344",
		Name:      "TypeError",
		Message:   "Cannot read properties of undefined for user 123e4567-e89b-12d3-a456-426614174000 at 0x10ab99f (order 994411)",
		Stack: "TypeError: Cannot read\n" +
			"    at submitOrder (https://cdn.example.com/assets/checkout-deadbeef.js:99:31)\n" +
			"    at onClick (https://cdn.example.com/assets/vendor.11223344.mjs:2100:15)",
	}, now)
	if err != nil {
		t.Fatalf("build record B: %v", err)
	}

	if recA.Fingerprint != recB.Fingerprint {
		t.Fatalf("expected identical fingerprint across build hashes and dynamic IDs:\nA=%s (%s)\nB=%s (%s)",
			recA.Fingerprint, recA.NormalizedStack, recB.Fingerprint, recB.NormalizedStack)
	}
	if recA.ID.Version() != 7 || recA.SessionID.Version() != 7 || recB.ID.Version() != 7 {
		t.Fatalf("expected UUID v7 error record/session IDs, got recA=%d sessA=%d recB=%d", recA.ID.Version(), recA.SessionID.Version(), recB.ID.Version())
	}
	if recA.URLPath != "/checkout" {
		t.Fatalf("expected normalized path /checkout, got %q", recA.URLPath)
	}
}

func TestTokenBucketLimiterIsolatesWebsitesAndRefills(t *testing.T) {
	limiter := NewTokenBucketLimiter(2, 3)
	siteA := uuid.New()
	siteB := uuid.New()
	t0 := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		if !limiter.Allow(siteA, t0) {
			t.Fatalf("expected burst token %d to be allowed", i)
		}
	}
	if limiter.Allow(siteA, t0) {
		t.Fatalf("expected 4th immediate request for siteA to be rate limited")
	}
	if !limiter.Allow(siteB, t0) {
		t.Fatalf("expected siteB to have independent token bucket")
	}
	if !limiter.Allow(siteA, t0.Add(600*time.Millisecond)) {
		t.Fatalf("expected token bucket to refill after 600ms at 2 req/s")
	}
}

func TestValidateStatus(t *testing.T) {
	for _, valid := range []string{"open", "RESOLVED", " ignored "} {
		if _, err := ValidateStatus(valid); err != nil {
			t.Fatalf("expected %q to be valid: %v", valid, err)
		}
	}
	if _, err := ValidateStatus("deleted"); err == nil {
		t.Fatalf("expected unknown status to fail")
	}
}
