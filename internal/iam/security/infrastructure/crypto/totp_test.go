package crypto

import (
	"encoding/base32"
	"testing"
	"time"
)

func TestRFC6238SHA256VectorAndFieldCipherRoundTrip(t *testing.T) {
	// RFC 6238 Appendix B SHA-256 32-byte ASCII secret vector:
	// At T=59s (step=1), 8-digit code is 46119246 -> 6-digit code is 119246.
	// At T=1111111109s, 8-digit code is 68084774 -> 6-digit code is 084774.
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890123456789012"))

	code1, step1, err := GenerateCodeAt(secret, time.Unix(59, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code1 != "119246" || step1 != 1 {
		t.Fatalf("RFC 6238 vector T=59 mismatch: got code=%s step=%d, want 119246 step=1", code1, step1)
	}

	code2, _, err := GenerateCodeAt(secret, time.Unix(1111111109, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code2 != "084774" {
		t.Fatalf("RFC 6238 vector T=1111111109 mismatch: got %s, want 084774", code2)
	}

	cipher, err := NewTOTPAndFieldCipher("unit-test-master-key")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := cipher.EncryptSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := cipher.DecryptSecret(enc)
	if err != nil || dec != secret {
		t.Fatalf("AES-256-GCM decrypt mismatch: got %q err=%v", dec, err)
	}

	// Tampering with ciphertext must fail authentication tag check.
	enc[len(enc)-1] ^= 0xff
	if _, err := cipher.DecryptSecret(enc); err == nil {
		t.Fatal("expected tampered ciphertext to fail decryption")
	}

	if step, ok := cipher.VerifyCode(secret, "119246", time.Unix(85, 0).UTC()); !ok || step != 1 {
		t.Fatalf("expected +1 skew window verification to pass on step 1, got ok=%v step=%d", ok, step)
	}
	if _, ok := cipher.VerifyCode(secret, "119246", time.Unix(180, 0).UTC()); ok {
		t.Fatal("expected expired TOTP outside skew window to fail")
	}
}
