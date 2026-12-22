package golden_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkworker "umami-go/internal/workspace/link/interfaces/worker"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

type offlineSpoolDB struct {
	database.TransactionManager
	err error
}

func (db *offlineSpoolDB) Begin(ctx context.Context) (database.Transaction, error) {
	if db.err != nil {
		return nil, db.err
	}
	return db.TransactionManager.Begin(ctx)
}

func TestSpoolsRetainBatchDuringOutage(t *testing.T) {
	db := &offlineSpoolDB{err: errors.New("database offline")}
	v := vitalsworker.NewSpool(vitalscmd.NewFlushVitals(db, nil, nil), time.Hour)
	e := teleworker.NewSpool(telecmd.NewFlushTelemetry(db, nil, nil), time.Hour)
	l := linkworker.NewHitSpool(linkcmd.NewFlushLinkHits(db, nil), time.Hour)
	for range 10 {
		if !v.Enqueue(vitalsdomain.VitalRecord{ID: uuid.New()}) ||
			!e.Enqueue(teledomain.ErrorRecord{ID: uuid.New()}) ||
			!l.Enqueue(linkdomain.LinkHit{ID: uuid.New(), LinkID: uuid.New()}) {
			t.Fatal("batch rejected")
		}
	}
	type queue interface {
		FlushOnce(context.Context) (int, error)
		PendingCount() int
	}
	for name, spool := range map[string]queue{"vitals": v, "telemetry": e, "link": l} {
		t.Run(name, func(t *testing.T) {
			for attempt := 1; attempt <= 2; attempt++ {
				n, err := spool.FlushOnce(t.Context())
				if n != 0 || !errors.Is(err, db.err) || spool.PendingCount() != 10 {
					t.Fatalf("attempt %d: expected all records pending, got n=%d err=%v pending=%d", attempt, n, err, spool.PendingCount())
				}
			}
		})
	}
}

func TestSpoolIsolatesInvalidRecordAfterRecoveryPG18(t *testing.T) {
	pool, manager, cleanup := openP0TestSchema(t, "spool_recovery")
	defer cleanup()
	ctx := t.Context()
	wRepo := websiterepo.NewWebsiteRepo()
	_, site := seedP0UserAndSite(t, ctx, manager, userrepo.NewUserRepo(), wRepo, "spool", "spool.example.com", "UTC")
	db := &offlineSpoolDB{TransactionManager: manager, err: errors.New("offline")}
	q := vitalsworker.NewSpool(vitalscmd.NewFlushVitals(db, vitalsrepo.NewVitalsRepo(), wRepo), time.Hour)
	records := make([]vitalsdomain.VitalRecord, 11)
	for i := range records {
		records[i] = vitalsdomain.VitalRecord{
			ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), CreatedAt: time.Now().UTC(),
			MetricName: "LCP", MetricValue: 1200, Rating: "good",
		}
	}
	records[5].MetricValue = -1
	if !q.EnqueueBatch(records) {
		t.Fatal("enqueue rejected")
	}
	if _, err := q.FlushOnce(ctx); !errors.Is(err, db.err) || q.PendingCount() != len(records) {
		t.Fatalf("unexpected outage result: err=%v pending=%d", err, q.PendingCount())
	}
	db.err = nil
	if n, err := q.FlushOnce(ctx); err != nil || n != 10 || q.RejectedCount() != 1 || q.PendingCount() != 0 {
		t.Fatalf("recovery: n=%d err=%v rejected=%d pending=%d", n, err, q.RejectedCount(), q.PendingCount())
	}
	if !q.Enqueue(records[0]) {
		t.Fatal("replay rejected")
	}
	if n, err := q.FlushOnce(ctx); err != nil || n != 0 || q.PendingCount() != 0 {
		t.Fatalf("replay: n=%d err=%v pending=%d", n, err, q.PendingCount())
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ingest_web_vitals WHERE website_id=$1", site).Scan(&count); err != nil || count != 10 {
		t.Fatalf("stored count=%d err=%v", count, err)
	}
}
