package golden_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	fxapp "umami-go/cmd/fx"
	rolluprepo "umami-go/internal/analytics/rollup/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	eventrepo "umami-go/internal/ingest/event/infrastructure/repository"
	eventwal "umami-go/internal/ingest/event/infrastructure/wal"
	eventworker "umami-go/internal/ingest/event/interfaces/worker"
	telecmd "umami-go/internal/ingest/telemetry/application/command"
	teledomain "umami-go/internal/ingest/telemetry/domain"
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	websitecmd "umami-go/internal/workspace/website/application/command"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

type lifecycleSample struct {
	event  eventdomain.NormalizedEvent
	vital  vitalsdomain.VitalRecord
	report teledomain.ErrorRecord
}

func buildLifecycleSample(t *testing.T, site uuid.UUID, at, received time.Time) lifecycleSample {
	t.Helper()
	ev, err := eventdomain.NormalizeEvent(eventdomain.RawCollectInput{
		WebsiteID: site, URL: "/test", Timestamp: at, Now: received,
		UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36",
	})
	if err != nil {
		t.Fatal(err)
	}
	vital, err := vitalsdomain.BuildVitalRecord(vitalsdomain.VitalInput{WebsiteID: site, MetricName: "LCP", MetricValue: 350, CreatedAt: at}, received)
	if err != nil {
		t.Fatal(err)
	}
	report, err := teledomain.BuildErrorRecord(teledomain.ErrorInput{WebsiteID: site, Message: "same fingerprint", OccurredAt: at}, received)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycleSample{ev, vital, report}
}

func checkLifecycleTotals(t *testing.T, pool *pgxpool.Pool, site uuid.UUID, want int) {
	t.Helper()
	var got [6]int
	err := pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM ingest_website_events WHERE website_id=$1),
		(SELECT count(*) FROM ingest_batch_watermark WHERE website_id=$1),
		(SELECT count(*) FROM ingest_web_vitals WHERE website_id=$1),
		(SELECT count(*) FROM ingest_error_events WHERE website_id=$1),
		(SELECT count(*) FROM ingest_error_issues WHERE website_id=$1),
		(SELECT COALESCE(sum(occurrences),0) FROM ingest_error_issues WHERE website_id=$1)`, site).
		Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5])
	if err != nil || got != [6]int{want, want, want, want, want, want} {
		t.Fatalf("site %s events/watermarks/vitals/errors/issues/occurrences=%v want each %d err=%v", site, got, want, err)
	}
}

func TestPhase9QueuedLifecyclePG18(t *testing.T) {
	pool, mgr, cleanup := openP0TestSchema(t, "p9_lifecycle")
	defer cleanup()
	ctx := t.Context()
	sites, users := websiterepo.NewWebsiteRepo(), userrepo.NewUserRepo()
	owner, resetSite := seedP0UserAndSite(t, ctx, mgr, users, sites, "reset", "reset.example", "UTC")
	deletedOwner, deletedSite := seedP0UserAndSite(t, ctx, mgr, users, sites, "deleted", "deleted.example", "UTC")
	_, activeSite := seedP0UserAndSite(t, ctx, mgr, users, sites, "active", "active.example", "UTC")
	events := eventcmd.NewFlushEvents(mgr, eventrepo.NewEventRepo()).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(sites))
	vitals := vitalsworker.NewSpool(vitalscmd.NewFlushVitals(mgr, vitalsrepo.NewVitalsRepo(), fxapp.NewVitalsWebsiteLifecycleAdapter(sites)), time.Hour)
	telemetry := teleworker.NewSpool(telecmd.NewFlushTelemetry(mgr, telerepo.NewTelemetryRepo(), fxapp.NewTelemetryWebsiteLifecycleAdapter(sites)), time.Hour)
	path := filepath.Join(t.TempDir(), "lifecycle.wal")
	open := func() *eventwal.RingWAL {
		t.Helper()
		w, err := eventwal.Open(path, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	defer func() { _ = w.Close() }()
	enqueue := func(s lifecycleSample) {
		t.Helper()
		if !vitals.Enqueue(s.vital) || !telemetry.Enqueue(s.report) {
			t.Fatal("queue rejected sample")
		}
		if err := w.Append(s.event); err != nil {
			t.Fatal(err)
		}
	}
	drain := func(want int) {
		t.Helper()
		if n, err := eventworker.NewFlusher(w, events, 100, time.Hour).FlushOnce(ctx); err != nil || n != int64(want) || w.PendingCount() != 0 {
			t.Fatalf("events=%d pending=%d err=%v", n, w.PendingCount(), err)
		}
		if n, err := vitals.FlushOnce(ctx); err != nil || n != want || vitals.PendingCount() != 0 || vitals.RejectedCount() != 0 {
			t.Fatalf("vitals=%d pending=%d rejected=%d err=%v", n, vitals.PendingCount(), vitals.RejectedCount(), err)
		}
		if n, err := telemetry.FlushOnce(ctx); err != nil || n != want || telemetry.PendingCount() != 0 || telemetry.RejectedCount() != 0 {
			t.Fatalf("telemetry=%d pending=%d rejected=%d err=%v", n, telemetry.PendingCount(), telemetry.RejectedCount(), err)
		}
	}
	before := time.Now().UTC().Add(-time.Minute)
	enqueue(buildLifecycleSample(t, resetSite, before, before))
	drain(1)
	checkLifecycleTotals(t, pool, resetSite, 1)

	// 将正常站点与过期、软删、不存在的记录混在同一批。旧客户端时间还可能领先服务器。
	old := buildLifecycleSample(t, resetSite, before, before)
	skewed := buildLifecycleSample(t, resetSite, before.Add(3*time.Minute), before)
	deleted := buildLifecycleSample(t, deletedSite, before, before)
	active := buildLifecycleSample(t, activeSite, before, before)
	for _, s := range []lifecycleSample{old, active, skewed, deleted, buildLifecycleSample(t, uuid.New(), before, before)} {
		enqueue(s)
	}
	perms := fxapp.NewWebsiteTeamPermissionAdapter(teamrepo.NewTeamRepo())
	purge := fxapp.NewWebsiteDataPurgerAdapter(eventrepo.NewEventRepo(), telerepo.NewTelemetryRepo(), vitalsrepo.NewVitalsRepo(), rolluprepo.NewRollupRepo())
	site, err := websitecmd.NewResetWebsite(mgr, sites, perms, purge).Handle(ctx, websitecmd.ResetWebsiteInput{UserID: owner, WebsiteID: resetSite})
	if err != nil || site.ResetAt == nil {
		t.Fatalf("reset failed: %v", err)
	}
	if err := websitecmd.NewDeleteWebsite(mgr, sites, perms).Handle(ctx, websitecmd.DeleteWebsiteInput{UserID: deletedOwner, WebsiteID: deletedSite}); err != nil {
		t.Fatal(err)
	}
	// 事件 WAL 重启重放后仍应保留服务器接收时间。
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = open()
	after := site.ResetAt.Add(time.Second)
	enqueue(buildLifecycleSample(t, resetSite, before, after))
	enqueue(buildLifecycleSample(t, deletedSite, after, after))
	drain(1)
	checkLifecycleTotals(t, pool, resetSite, 0)
	checkLifecycleTotals(t, pool, deletedSite, 0)
	checkLifecycleTotals(t, pool, activeSite, 1)

	fresh := buildLifecycleSample(t, resetSite, after, after)
	for _, want := range []int{1, 0} {
		for _, s := range []lifecycleSample{skewed, deleted, fresh, active} {
			enqueue(s)
		}
		drain(want)
		checkLifecycleTotals(t, pool, resetSite, 1)
		checkLifecycleTotals(t, pool, activeSite, 1)
		checkLifecycleTotals(t, pool, deletedSite, 0)
	}
	enqueue(old)
	drain(0)
}

type observedPurge struct {
	websitedomain.WebsiteDataPurger
	started atomic.Bool
}

func (p *observedPurge) PurgeWebsiteDataTx(ctx context.Context, site uuid.UUID) error {
	p.started.Store(true)
	return p.WebsiteDataPurger.PurgeWebsiteDataTx(ctx, site)
}

// 两条连接分别持有和等待站点行锁。直接核对数据库的阻塞关系，避免以睡眠推断并发时序。
func lifecycleLockOrder(t *testing.T, pool *pgxpool.Pool, first, second func(context.Context) error, purge *observedPurge, resetFirst bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if err := first(database.WithTx(ctx, holder)); err != nil {
		t.Fatal(err)
	}
	waiter, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pid := waiter.Conn().PgConn().PID()
	done := make(chan error, 1)
	go func() {
		defer func() { _ = waiter.Rollback(ctx) }()
		if err := second(database.WithTx(ctx, waiter)); err != nil {
			done <- err
			return
		}
		done <- waiter.Commit(ctx)
	}()
	for {
		var blocked bool
		if err := holder.QueryRow(ctx, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", int64(pid)).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("second operation bypassed lifecycle lock: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if purge.started.Load() != resetFirst {
		t.Fatal("reset began purge before obtaining the website lock")
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPhase9LifecycleLockOrderPG18(t *testing.T) {
	pool, mgr, cleanup := openP0TestSchema(t, "p9_locks")
	defer cleanup()
	sites := websiterepo.NewWebsiteRepo()
	uid, site := seedP0UserAndSite(t, t.Context(), mgr, userrepo.NewUserRepo(), sites, "locking", "locks.example", "UTC")
	events := eventcmd.NewFlushEvents(mgr, eventrepo.NewEventRepo()).WithWebsiteLifecycleReader(fxapp.NewWebsiteLifecycleAdapter(sites))
	vitals := vitalscmd.NewFlushVitals(mgr, vitalsrepo.NewVitalsRepo(), fxapp.NewVitalsWebsiteLifecycleAdapter(sites))
	telemetry := telecmd.NewFlushTelemetry(mgr, telerepo.NewTelemetryRepo(), fxapp.NewTelemetryWebsiteLifecycleAdapter(sites))
	for _, channel := range []string{"events", "vitals", "telemetry"} {
		for _, resetFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/resetFirst=%t", channel, resetFirst), func(t *testing.T) {
				now := time.Now().UTC()
				sample := buildLifecycleSample(t, site, now, now)
				purge := &observedPurge{WebsiteDataPurger: fxapp.NewWebsiteDataPurgerAdapter(eventrepo.NewEventRepo(), telerepo.NewTelemetryRepo(), vitalsrepo.NewVitalsRepo(), rolluprepo.NewRollupRepo())}
				reset := func(ctx context.Context) error {
					_, err := websitecmd.NewResetWebsite(mgr, sites, fxapp.NewWebsiteTeamPermissionAdapter(teamrepo.NewTeamRepo()), purge).Handle(ctx, websitecmd.ResetWebsiteInput{UserID: uid, WebsiteID: site})
					return err
				}
				flush := func(ctx context.Context) error {
					var n int
					var err error
					switch channel {
					case "events":
						var written int64
						written, err = events.Handle(ctx, []eventdomain.NormalizedEvent{sample.event})
						n = int(written)
					case "vitals":
						n, err = vitals.Handle(ctx, []vitalsdomain.VitalRecord{sample.vital})
					case "telemetry":
						n, err = telemetry.Handle(ctx, []teledomain.ErrorRecord{sample.report})
					}
					if err != nil {
						return err
					}
					if (resetFirst && n != 0) || (!resetFirst && n != 1) {
						return fmt.Errorf("unexpected inserted count %d", n)
					}
					return nil
				}
				first, second := flush, reset
				if resetFirst {
					first, second = reset, flush
				}
				lifecycleLockOrder(t, pool, first, second, purge, resetFirst)
				checkLifecycleTotals(t, pool, site, 0)
			})
		}
	}
}
