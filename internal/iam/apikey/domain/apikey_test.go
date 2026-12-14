package domain_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"umami-go/internal/iam/apikey/domain"
)

func TestGenerateAndHashKey(t *testing.T) {
	prefix, raw, hash, err := domain.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(prefix, domain.KeyPrefixMarker) || !strings.HasPrefix(raw, prefix+"_") {
		t.Fatalf("unexpected key format: prefix=%q raw=%q", prefix, raw)
	}
	if len(hash) != 64 || domain.HashKey(raw) != hash {
		t.Fatalf("hash mismatch: len=%d", len(hash))
	}

	b, err := json.Marshal(domain.APIKey{
		ID:        uuid.New(),
		UserID:    uuid.New(),
		Name:      "CI Key",
		KeyPrefix: prefix,
		KeyHash:   hash,
		Scopes:    []string{"analytics:read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), hash) {
		t.Fatalf("key_hash must never be serialized to JSON: %s", string(b))
	}
}

func TestValidateNewKey(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	if _, _, err := domain.ValidateNewKey("", []string{"analytics:read"}, nil, now); err == nil {
		t.Fatal("expected error for blank name")
	}
	if _, _, err := domain.ValidateNewKey("bad scope", []string{"admin:root"}, nil, now); err == nil {
		t.Fatal("expected error for non-whitelisted scope")
	}
	past := now.Add(-time.Minute)
	if _, _, err := domain.ValidateNewKey("expired", []string{"analytics:read"}, &past, now); err == nil {
		t.Fatal("expected error for past expiry")
	}
	tooFar := now.Add(400 * 24 * time.Hour)
	if _, _, err := domain.ValidateNewKey("too far", []string{"analytics:read"}, &tooFar, now); err == nil {
		t.Fatal("expected error for >365d expiry")
	}
	validExp := now.Add(30 * 24 * time.Hour)
	name, scopes, err := domain.ValidateNewKey("  BI Exporter ", []string{"analytics:read", "analytics:read", "websites:read"}, &validExp, now)
	if err != nil || name != "BI Exporter" || len(scopes) != 2 {
		t.Fatalf("unexpected valid result: name=%q scopes=%v err=%v", name, scopes, err)
	}
}
