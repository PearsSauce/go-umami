package fxapp

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventworker "umami-go/internal/ingest/event/interfaces/worker"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	health "umami-go/internal/platform/health/domain"
	settings "umami-go/internal/platform/settings/domain"
	linkworker "umami-go/internal/workspace/link/interfaces/worker"
	"umami-go/shared/infrastructure/database"
	"umami-go/shared/infrastructure/spool"
)

type healthSource struct {
	pools   *dbPools
	wal     *eventwal.RingWAL
	flusher *eventworker.Flusher
	queues  []interface{ Stats() spool.Stats }
	gc      settings.RetentionPurger
}

func NewHealthRuntimeSource(pools *dbPools, wal *eventwal.RingWAL, flusher *eventworker.Flusher, vitals *vitalsworker.Spool, telemetry *teleworker.Spool, hits *linkworker.HitSpool, gc settings.RetentionPurger) health.RuntimeSource {
	return &healthSource{pools: pools, wal: wal, flusher: flusher, queues: []interface{ Stats() spool.Stats }{vitals, telemetry, hits}, gc: gc}
}

func (a *healthSource) Local() health.Snapshot {
	var s health.Snapshot
	var w health.Queue
	w.Name, w.Persistent = "events", true
	w.Pending, w.UsedBytes, w.CapacityBytes, w.OldestAt, w.Rejected, w.Stopped = a.wal.Stats()
	w.Successes, w.Failures = a.flusher.FlushCounts()
	s.Queues = append(s.Queues, w)
	for _, q := range a.queues {
		stat := q.Stats()
		s.Queues = append(s.Queues, health.Queue{Name: stat.Name, Capacity: stat.Capacity, Pending: stat.Pending,
			OldestAt: stat.OldestAt, Persistent: stat.Persistent, Successes: stat.FlushSuccesses,
			Failures: stat.FlushFailures, Rejected: stat.Rejected, Dropped: stat.Dropped})
	}
	if gc, ok := a.gc.(interface{ ConsecutiveFailures() uint64 }); ok {
		s.GCFailures = gc.ConsecutiveFailures()
	}
	addPool := func(name string, pool *pgxpool.Pool) {
		stats := pool.Stat()
		s.Pools = append(s.Pools, health.Pool{Name: name, Acquired: stats.AcquiredConns(), Capacity: stats.MaxConns()})
	}
	addPool("primary", a.pools.primary)
	if a.pools.replica != nil {
		s.ReplicaConfigured = true
		addPool("replica", a.pools.replica)
	}
	return s
}

func (a *healthSource) DatabaseStatus(ctx context.Context) (string, string) {
	report, err := database.CheckDatabaseUpgrade(ctx, a.pools.primary, OrderedSeatMigrations())
	if err != nil && (ctx.Err() != nil || report.Database == "") {
		return "unknown", ""
	}
	return report.Status, report.TimescaleVersion
}
