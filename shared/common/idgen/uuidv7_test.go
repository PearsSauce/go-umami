package idgen_test

import (
	"testing"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

func TestUUIDv7VersionVariantAndUniqueness(t *testing.T) {
	const count = 64
	seen := make(map[uuid.UUID]struct{}, count)
	var prev string
	for i := 0; i < count; i++ {
		id, err := idgen.NewV7()
		if err != nil {
			t.Fatalf("NewV7() unexpected error: %v", err)
		}
		if id.Version() != 7 {
			t.Fatalf("expected UUID version 7, got %d (%s)", id.Version(), id)
		}
		if id.Variant() != uuid.RFC4122 {
			t.Fatalf("expected RFC4122 variant, got %v (%s)", id.Variant(), id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate UUID v7 generated: %s", id)
		}
		seen[id] = struct{}{}

		// 同一毫秒内 google/uuid v7 保持单调递增序列，字典序应严格递增。
		cur := id.String()
		if prev != "" && cur <= prev {
			t.Fatalf("expected monotonic UUID v7 ordering, got prev=%s cur=%s", prev, cur)
		}
		prev = cur
	}

	mustID := idgen.MustNewV7()
	if mustID.Version() != 7 || mustID.Variant() != uuid.RFC4122 {
		t.Fatalf("MustNewV7() expected RFC4122 v7, got version=%d variant=%v", mustID.Version(), mustID.Variant())
	}
}
