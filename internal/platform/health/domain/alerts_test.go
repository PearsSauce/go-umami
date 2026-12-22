package domain

import (
	"testing"
	"time"
)

func TestAlertWindowsAndThresholds(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	sample := func(at time.Time, depth int) *Snapshot {
		return &Snapshot{SampledAt: at, DatabaseStatus: "degraded", Backlog: &Backlog{},
			Pools:  []Pool{{Name: "primary", Acquired: 9, Capacity: 10}},
			Queues: []Queue{{Name: "events", Pending: depth, UsedBytes: 69, CapacityBytes: 100, OldestAt: at.Add(-time.Minute), Successes: 100}}}
	}
	first := sample(now.Add(-Window), 1)
	mid := sample(now.Add(-time.Minute), 3)
	s := sample(now, 4)
	s.Queues[0].Successes = 199
	s.Queues[0].Failures = 1
	Evaluate(s, []*Snapshot{mid})
	if len(s.Alerts) != 0 || s.Queues[0].FailureRatio != 0.01 {
		t.Fatalf("premature alert: %+v", s)
	}
	s.Queues[0].UsedBytes = 90
	s.Queues[0].Failures = 2
	s.Queues[0].Dropped = 1
	s.Queues[0].OldestAt = now.Add(-61 * time.Second)
	s.Backlog = &Backlog{RollupSeconds: 301, BackfillSeconds: 86401, FailedCompression: 1}
	lag := int64(31)
	s.ReplicaConfigured = true
	s.ReplicaLag = &lag
	s.GCFailures = 2
	Evaluate(s, []*Snapshot{first, mid})
	want := map[string]bool{"capacity": true, "loss": true, "gc": true, "compression": true, "oldest": false, "pool_busy": false, "lag": false, "rollup": false, "backfill": false, "growing": false, "flush_errors": false}
	for _, a := range s.Alerts {
		if critical, ok := want[a.Code]; !ok || critical != (a.Level == "critical") {
			t.Errorf("unexpected alert %+v", a)
		}
		delete(want, a.Code)
	}
	if len(want) > 0 {
		t.Fatalf("missing alerts %v", want)
	}
	recovered := sample(now.Add(Window), 0)
	recovered.Queues[0].Dropped = 1
	recovered.Queues[0].Failures = 2
	recovered.Queues[0].Successes = 200
	recovered.Pools[0].Acquired = 1
	Evaluate(recovered, []*Snapshot{s})
	if len(recovered.Alerts) != 0 {
		t.Fatalf("stale alerts %+v", recovered)
	}
}

func TestAlertUnavailableSources(t *testing.T) {
	s := Snapshot{ReplicaConfigured: true, DatabaseStatus: "blocked"}
	Evaluate(&s, nil)
	if len(s.Alerts) != 3 {
		t.Fatalf("missing unavailable sources %+v", s.Alerts)
	}
}
