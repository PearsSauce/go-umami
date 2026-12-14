package domain

import (
	"errors"
	"testing"
)

func TestStepUpRejectsPasswordAndSplitsVerificationPaths(t *testing.T) {
	if _, err := ValidateStepUpMethod("password"); !errors.Is(err, ErrPasswordNotAllowedForStepUp) {
		t.Fatalf("expected ErrPasswordNotAllowedForStepUp, got %v", err)
	}
	if _, err := ValidateTOTPCodeFormat("ABCD-EFGH"); !errors.Is(err, ErrInvalidTOTPFormat) {
		t.Fatalf("recovery code must be rejected by 6-digit TOTP validator, got %v", err)
	}
	if code, err := NormalizeRecoveryCode("abcd efgh"); err != nil || code != "ABCD-EFGH" {
		t.Fatalf("unexpected normalized recovery code: %q err=%v", code, err)
	}

	disabledMethods := ComputeAvailableStepUpMethods(false, 8)
	if len(disabledMethods) != 0 {
		t.Fatalf("expected zero step-up methods when 2FA disabled, got %v", disabledMethods)
	}
	enabledMethods := ComputeAvailableStepUpMethods(true, 4)
	if len(enabledMethods) != 2 || enabledMethods[0] != MethodTOTP || enabledMethods[1] != MethodRecoveryCode {
		t.Fatalf("unexpected enabled step-up methods: %v", enabledMethods)
	}
}

func TestGenerateRecoveryCodesAndStepUpTicket(t *testing.T) {
	plain, hashes, err := GenerateRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != RecoveryCodeCount || len(hashes) != RecoveryCodeCount {
		t.Fatalf("expected %d recovery codes, got %d", RecoveryCodeCount, len(plain))
	}
	for i := range plain {
		if HashToken(plain[i]) != hashes[i] {
			t.Fatalf("hash mismatch at index %d", i)
		}
	}
	raw, hash, err := GenerateStepUpRawTicket()
	if err != nil || raw == "" || HashToken(raw) != hash {
		t.Fatalf("invalid step-up ticket generation: raw=%q err=%v", raw, err)
	}
}
