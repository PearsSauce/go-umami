package ingest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

type sample struct {
	site               uuid.UUID
	occurred, received time.Time
}

func sampleFields(s *sample) (uuid.UUID, time.Time, time.Time) {
	return s.site, s.occurred, s.received
}

func TestFilterBatchLifecycle(t *testing.T) {
	reset, active, missing := uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 12, 20, 12, 30, 0, 0, time.UTC)
	before, after := at.Add(-time.Microsecond), at.Add(time.Minute)
	batch := []sample{
		{active, before, before},
		{reset, before, after},
		{reset, after, before},
		{missing, after, after},
		{reset, at, at},
		{reset, after, time.Time{}},
		{reset, before, time.Time{}},
	}
	initial := slices.Clone(batch)
	calls := 0
	lock := func(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]time.Time, error) {
		calls++
		if !slices.Equal(ids, []uuid.UUID{active, reset, missing}) {
			t.Fatalf("unexpected site keys %v", ids)
		}
		return map[uuid.UUID]time.Time{active: {}, reset: at}, nil
	}
	got, err := FilterBatch(t.Context(), batch, lock, sampleFields)
	if err != nil || calls != 1 || !slices.Equal(got, []sample{initial[0], initial[4], initial[5]}) {
		t.Fatalf("kept=%v lookups=%d err=%v", got, calls, err)
	}
	if !slices.Equal(batch, initial) {
		t.Fatal("filter changed queued records before commit")
	}
}

func TestFilterBatchLookupFailureAndEmptyBatch(t *testing.T) {
	failure := errors.New("unavailable")
	calls := 0
	lock := func(context.Context, []uuid.UUID) (map[uuid.UUID]time.Time, error) {
		calls++
		return nil, failure
	}
	if got, err := FilterBatch(t.Context(), nil, lock, sampleFields); len(got) != 0 || err != nil || calls != 0 {
		t.Fatalf("empty batch result=%v calls=%d err=%v", got, calls, err)
	}
	if got, err := FilterBatch(t.Context(), []sample{{site: uuid.New()}}, lock, sampleFields); len(got) != 0 || !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("lookup failure result=%v calls=%d err=%v", got, calls, err)
	}
}
