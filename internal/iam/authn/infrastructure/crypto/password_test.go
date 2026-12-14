package crypto

import (
	"errors"
	"testing"
)

func TestArgon2idHashAndVerify(t *testing.T) {
	hasher := NewArgon2idHasher()
	if _, err := hasher.Hash("short"); !errors.Is(err, ErrPasswordLength) {
		t.Fatalf("expected ErrPasswordLength, got %v", err)
	}

	encoded, err := hasher.Hash("StrongPassw0rd!")
	if err != nil {
		t.Fatalf("hash failed: %v", err)
	}
	ok, err := hasher.Verify("StrongPassw0rd!", encoded)
	if err != nil || !ok {
		t.Fatalf("expected verify true, got ok=%v err=%v", ok, err)
	}
	ok, err = hasher.Verify("WrongPassw0rd!", encoded)
	if err != nil || ok {
		t.Fatalf("expected verify false, got ok=%v err=%v", ok, err)
	}
	hasher.BurnPasswordCycle()
}
