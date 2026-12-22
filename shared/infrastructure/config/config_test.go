package config

import "testing"

func TestIngestWALSyncOnAppend(t *testing.T) {
	for raw, want := range map[string]bool{"": false, "true": true, "false": false} {
		t.Setenv("INGEST_WAL_SYNC_ON_APPEND", raw)
		if got := LoadEnv().IngestWALSyncOnAppend; got != want {
			t.Errorf("INGEST_WAL_SYNC_ON_APPEND=%q: got %t, want %t", raw, got, want)
		}
	}
}

func TestAppEnvAndProductionSafetyValidation(t *testing.T) {
	t.Setenv("APP_ENV", "")
	t.Setenv("INGEST_SALT", "")
	t.Setenv("FIELD_ENCRYPTION_KEY", "")

	prodDefault := LoadEnv()
	if !prodDefault.IsProd() || prodDefault.IsDev() || prodDefault.AppEnv != EnvProd {
		t.Fatalf("expected default APP_ENV to be prod, got %+v", prodDefault.AppEnv)
	}
	if err := prodDefault.ValidateProductionSafety(); err == nil {
		t.Fatal("expected prod mode with empty secrets to fail production safety validation")
	}

	prodWeak := EnvConfig{
		AppEnv:             EnvProd,
		IngestSalt:         "umami-dev-salt",
		FieldEncryptionKey: "a-very-strong-random-prod-key-1234567890",
	}
	if err := prodWeak.ValidateProductionSafety(); err == nil {
		t.Fatal("expected prod mode with dev fallback INGEST_SALT to fail validation")
	}

	prodValid := EnvConfig{
		AppEnv:             EnvProd,
		IngestSalt:         "prod-high-entropy-salt-9876543210abcdef",
		FieldEncryptionKey: "prod-high-entropy-field-key-9876543210abcdef",
	}
	if err := prodValid.ValidateProductionSafety(); err != nil {
		t.Fatalf("expected valid prod secrets to pass, got %v", err)
	}

	t.Setenv("APP_ENV", "dev")
	devCfg := LoadEnv()
	if !devCfg.IsDev() || devCfg.IsProd() {
		t.Fatalf("expected APP_ENV=dev to enable dev mode, got %q", devCfg.AppEnv)
	}
	if err := devCfg.ValidateProductionSafety(); err != nil {
		t.Fatalf("expected dev mode fallback secrets to pass, got %v", err)
	}
}

func TestTrustedProxyConfigLoading(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	t.Setenv("TRUSTED_CLIENT_IP_HEADER", "True-Client-IP")

	cfg := LoadEnv()
	if len(cfg.TrustedProxyCIDRs) == 0 {
		t.Fatal("expected default trusted proxy CIDRs to be populated")
	}
	if len(cfg.TrustedClientIPHeaders) != 1 || cfg.TrustedClientIPHeaders[0] != "True-Client-IP" {
		t.Fatalf("expected True-Client-IP header, got %+v", cfg.TrustedClientIPHeaders)
	}

	t.Setenv("TRUSTED_PROXY_CIDRS", "none")
	disabled := LoadEnv()
	if !disabled.TrustedProxyDisabled || len(disabled.TrustedProxyCIDRs) != 0 {
		t.Fatalf("expected TRUSTED_PROXY_CIDRS=none to disable proxy trust, got disabled=%v cidrs=%+v",
			disabled.TrustedProxyDisabled, disabled.TrustedProxyCIDRs)
	}
}

func TestSpoolStorageSettings(t *testing.T) {
	t.Setenv("SPOOL_DIR", "")
	t.Setenv("VITALS_SPOOL_CAPACITY", "0")
	t.Setenv("TELEMETRY_SPOOL_CAPACITY", "65537")
	t.Setenv("LINK_HITS_SPOOL_CAPACITY", "invalid")
	got := LoadEnv()
	if got.SpoolDir != "" || got.VitalsSpoolCapacity != 4096 || got.TelemetrySpoolCapacity != 4096 || got.LinkHitsSpoolCapacity != 4096 {
		t.Fatal("spool defaults changed")
	}
	t.Setenv("SPOOL_DIR", " /data/spools ")
	t.Setenv("VITALS_SPOOL_CAPACITY", "1")
	t.Setenv("TELEMETRY_SPOOL_CAPACITY", "4098")
	t.Setenv("LINK_HITS_SPOOL_CAPACITY", "65536")
	got = LoadEnv()
	if got.SpoolDir != "/data/spools" || got.VitalsSpoolCapacity != 1 || got.TelemetrySpoolCapacity != 4098 || got.LinkHitsSpoolCapacity != 65536 {
		t.Fatal("spool configuration lost")
	}
}
