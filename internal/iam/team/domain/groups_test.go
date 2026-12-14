package domain

import "testing"

func TestValidateCatalogs(t *testing.T) {
	if err := ValidateCatalogs(); err != nil {
		t.Fatalf("permission catalog validation failed: %v", err)
	}
}
