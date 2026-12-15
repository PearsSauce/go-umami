package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewWebsiteValidatesReportTimezone(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	w, err := NewWebsite(uuid.New(), uuid.New(), nil, "Main Site", "example.com", "Asia/Shanghai", now)
	if err != nil {
		t.Fatalf("expected valid website, got %v", err)
	}
	if w.ReportTimezone != "Asia/Shanghai" {
		t.Fatalf("expected Asia/Shanghai, got %s", w.ReportTimezone)
	}

	if _, err := NewWebsite(uuid.New(), uuid.New(), nil, "Main Site", "example.com", "Mars/Olympus", now); !errors.Is(err, ErrInvalidTimezone) {
		t.Fatalf("expected ErrInvalidTimezone, got %v", err)
	}
}

func TestValidateFields(t *testing.T) {
	name, domain, tz, err := ValidateFields("  Marketing  ", "  docs.example.com  ", "")
	if err != nil {
		t.Fatalf("expected valid fields, got %v", err)
	}
	if name != "Marketing" || domain != "docs.example.com" || tz != "UTC" {
		t.Fatalf("unexpected normalized fields: %q %q %q", name, domain, tz)
	}
	if _, _, _, err := ValidateFields("   ", "example.com", "UTC"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}
	if _, _, _, err := ValidateFields("Site", "bad domain.com", "UTC"); !errors.Is(err, ErrInvalidDomain) {
		t.Fatalf("expected ErrInvalidDomain, got %v", err)
	}
	if _, _, _, err := ValidateFields("Site", "example.com", "Invalid/Zone"); !errors.Is(err, ErrInvalidTimezone) {
		t.Fatalf("expected ErrInvalidTimezone, got %v", err)
	}
}
