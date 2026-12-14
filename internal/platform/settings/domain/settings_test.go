package domain

import (
	"testing"
	"time"
)

func TestValidateRuntimeSettingsAndSSRFGuard(t *testing.T) {
	cfg := DefaultRuntimeSettings()
	cfg.AllowedWebhookDomains = []string{"hooks.example.com", "HOOKS.EXAMPLE.COM", "alerts.company.org"}
	clean, err := ValidateRuntimeSettings(cfg)
	if err != nil {
		t.Fatalf("expected valid runtime settings: %v", err)
	}
	if len(clean.AllowedWebhookDomains) != 2 || clean.AllowedWebhookDomains[0] != "hooks.example.com" {
		t.Fatalf("expected deduplicated lowercase domains, got %v", clean.AllowedWebhookDomains)
	}

	for _, badDomain := range []string{"localhost", "127.0.0.1", "169.254.169.254", "internal.local", "not a domain"} {
		bad := DefaultRuntimeSettings()
		bad.AllowedWebhookDomains = []string{badDomain}
		if _, err := ValidateRuntimeSettings(bad); err == nil {
			t.Fatalf("expected SSRF/invalid domain %q to be rejected", badDomain)
		}
	}

	badRet := DefaultRuntimeSettings()
	badRet.DefaultDataRetentionDays = 3
	if _, err := ValidateRuntimeSettings(badRet); err == nil {
		t.Fatal("expected retention <7 days to fail")
	}

	badRate := DefaultRuntimeSettings()
	badRate.ReplaySampleRate = 1.5
	if _, err := ValidateRuntimeSettings(badRate); err == nil {
		t.Fatal("expected sample rate >1.0 to fail")
	}

	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	rows, err := ToRows(clean, now)
	if err != nil {
		t.Fatal(err)
	}
	merged := MergeRows(rows)
	if merged.DefaultDataRetentionDays != 365 || len(merged.AllowedWebhookDomains) != 2 {
		t.Fatalf("round-trip merge mismatch: %+v", merged)
	}
}
