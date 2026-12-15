package domain

import "testing"

func TestNormalizeUsername(t *testing.T) {
	valid := []string{"admin", "alice_01", "bob.smith@example.com", "ops-team-2"}
	for _, v := range valid {
		got, err := NormalizeUsername("  " + v + "  ")
		if err != nil || got != v {
			t.Fatalf("expected %q valid, got (%q, %v)", v, got, err)
		}
	}

	invalid := []string{"", "ab", "bad user", "-leading", "中文名", "a;drop"}
	for _, v := range invalid {
		if _, err := NormalizeUsername(v); err == nil {
			t.Fatalf("expected %q invalid", v)
		}
	}
}

func TestValidateRoleAndPassword(t *testing.T) {
	for _, r := range []string{RoleAdmin, RoleUser, RoleViewOnly} {
		if _, err := ValidateRole(r); err != nil {
			t.Fatalf("expected role %q valid, got %v", r, err)
		}
	}
	if _, err := ValidateRole("superadmin"); err == nil {
		t.Fatal("expected unknown role rejected")
	}
	if err := ValidatePassword("short7"); err == nil {
		t.Fatal("expected 6-char password rejected")
	}
	if err := ValidatePassword("ValidPass2026!"); err != nil {
		t.Fatalf("expected valid password accepted, got %v", err)
	}
}

func TestNewUserIDUsesUUIDv7(t *testing.T) {
	id1, err := NewUserID()
	if err != nil {
		t.Fatalf("NewUserID failed: %v", err)
	}
	id2, err := NewUserID()
	if err != nil {
		t.Fatalf("NewUserID failed: %v", err)
	}
	if id1.Version() != 7 || id2.Version() != 7 {
		t.Fatalf("expected UUID version 7, got %d and %d", id1.Version(), id2.Version())
	}
	if id1 == id2 {
		t.Fatalf("expected distinct UUID v7 values, got %s", id1)
	}
}
