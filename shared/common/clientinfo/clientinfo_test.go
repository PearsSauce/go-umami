package clientinfo

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseUserAgent(t *testing.T) {
	b, osName, dev := ParseUserAgent("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/144.0.0.0 Safari/537.36")
	if b != "chrome" || osName != "Mac OS" || dev != "desktop" {
		t.Fatalf("unexpected desktop chrome parse: browser=%q os=%q device=%q", b, osName, dev)
	}

	b, osName, dev = ParseUserAgent("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1")
	if b != "safari" || osName != "iOS" || dev != "mobile" {
		t.Fatalf("unexpected iphone safari parse: browser=%q os=%q device=%q", b, osName, dev)
	}
}

func TestDeriveSessionIDDeterministic(t *testing.T) {
	siteID := uuid.MustParse("227fe340-7b48-4e13-9458-68f9e08d850d")
	period := MonthSaltPeriod(time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC))
	s1 := DeriveSessionID(siteID, "203.0.113.10", "Mozilla/5.0 Chrome/144", period, "salt-a")
	s2 := DeriveSessionID(siteID, "203.0.113.10", "Mozilla/5.0 Chrome/144", period, "salt-a")
	s3 := DeriveSessionID(siteID, "203.0.113.11", "Mozilla/5.0 Chrome/144", period, "salt-a")
	if s1 != s2 {
		t.Fatalf("expected deterministic session id, got %s != %s", s1, s2)
	}
	if s1 == s3 {
		t.Fatalf("expected distinct session id for different ip")
	}
}
