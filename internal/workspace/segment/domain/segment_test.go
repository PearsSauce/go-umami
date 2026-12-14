package domain_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"umami-go/internal/workspace/segment/domain"
)

func TestNewSegmentValidation(t *testing.T) {
	now := time.Now().UTC()
	if _, err := domain.NewSegment(uuid.New(), uuid.New(), uuid.New(), "invalid", "x", domain.SegmentParameters{
		Filters: []domain.FilterRule{{Column: "url_path", Op: "eq", Value: "/pricing"}},
	}, now); err == nil {
		t.Fatal("expected error for invalid kind")
	}

	if _, err := domain.NewSegment(uuid.New(), uuid.New(), uuid.New(), domain.KindSegment, "bad col", domain.SegmentParameters{
		Filters: []domain.FilterRule{{Column: "password_hash", Op: "eq", Value: "x"}},
	}, now); err == nil {
		t.Fatal("expected error for non-whitelisted column")
	}

	if _, err := domain.NewSegment(uuid.New(), uuid.New(), uuid.New(), domain.KindCohort, "ReDoS", domain.SegmentParameters{
		Filters: []domain.FilterRule{{Column: "url_path", Op: "regex", Value: "(a+)+$"}},
	}, now); err == nil {
		t.Fatal("expected error for nested quantifier regex")
	}

	seg, err := domain.NewSegment(uuid.New(), uuid.New(), uuid.New(), domain.KindSegment, "Pricing Github Traffic", domain.SegmentParameters{
		Filters:       []domain.FilterRule{{Column: "url_path", Op: "eq", Value: "/pricing"}, {Column: "utm_source", Op: "eq", Value: "github"}},
		DateRangeDays: 30,
	}, now)
	if err != nil || seg.Kind != domain.KindSegment || len(seg.Parameters) == 0 {
		t.Fatalf("unexpected valid segment: %+v err=%v", seg, err)
	}
}

func TestNewAnnotationValidation(t *testing.T) {
	now := time.Now().UTC()
	if _, _, err := domain.NewAnnotation(uuid.New(), uuid.New(), uuid.New(), "2026/03/08", "Release", "", now); err == nil {
		t.Fatal("expected error for malformed date")
	}
	if _, _, err := domain.NewAnnotation(uuid.New(), uuid.New(), uuid.New(), "2026-03-08", "   ", "", now); err == nil {
		t.Fatal("expected error for blank title")
	}
	ann, parsed, err := domain.NewAnnotation(uuid.New(), uuid.New(), uuid.New(), "2026-03-08", "v2.0 Launch", "Deployed single binary", now)
	if err != nil || ann.EventDate != "2026-03-08" || parsed.Year() != 2026 {
		t.Fatalf("unexpected annotation: %+v err=%v", ann, err)
	}
}
