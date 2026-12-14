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
