package config

import "testing"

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
