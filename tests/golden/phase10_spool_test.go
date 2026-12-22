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
	telerepo "umami-go/internal/ingest/telemetry/infrastructure/repository"
	teleworker "umami-go/internal/ingest/telemetry/interfaces/worker"
	vitalscmd "umami-go/internal/ingest/vitals/application/command"
	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	vitalsrepo "umami-go/internal/ingest/vitals/infrastructure/repository"
	vitalsworker "umami-go/internal/ingest/vitals/interfaces/worker"
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkworker "umami-go/internal/workspace/link/interfaces/worker"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
	"umami-go/shared/infrastructure/spool"
)

// 三路使用同一目录。第一次退出时数据库不可用，第二次退出时已提交但收不到确认。
func TestPhase10SpoolRecoveryPG18(t *testing.T) {
	pool, manager, cleanup := openP0TestSchema(t, "p10_spools")
	defer cleanup()
	ctx := t.Context()
	dir := t.TempDir()
	websites := websiterepo.NewWebsiteRepo()
	owner, site := seedP0UserAndSite(t, ctx, manager, userrepo.NewUserRepo(), websites, "spool", "spool.example", "UTC")
	linkID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_links(id,website_id,kind,name,slug,target_url,created_by,created_at,updated_at)
    VALUES($1,$2,'link','persistent','spool','https://example.test/target',$3,now(),now())`, linkID, site, owner); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	vital := vitalsdomain.VitalRecord{ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), CreatedAt: now, ReceivedAt: now, MetricName: "LCP", MetricValue: 1200, Rating: "good"}
	event := teledomain.ErrorRecord{ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), OccurredAt: now, ReceivedAt: now, Fingerprint: "p10", Name: "Error", Message: "恢复验证", URLPath: "/start", Metadata: []byte(`{"ok":true}`)}
	offline := errors.New("test unavailable")
	type lane interface {
		FlushOnce(context.Context) (int, error)
		Stop(context.Context) error
		Stats() spool.Stats
	}
	for _, step := range []struct {
		name    string
		tx      database.TransactionManager
		pending int
		wantErr error
	}{
		{"offline", &offlineSpoolDB{err: offline}, 1, offline},
		{"commit reply lost", lostReplyManager{manager}, 1, errCommitReplyLost},
		{"deduplicate replay", manager, 1, nil},
		{"already acknowledged", manager, 0, nil},
	} {
		tx := step.tx
		v, err := vitalsworker.OpenSpool(vitalscmd.NewFlushVitals(tx, vitalsrepo.NewVitalsRepo(), websites), time.Hour, dir, 2)
		if err != nil {
			t.Fatal(err)
		}
		e, err := teleworker.OpenSpool(telecmd.NewFlushTelemetry(tx, telerepo.NewTelemetryRepo(), websites), time.Hour, dir, 3)
		if err != nil {
			t.Fatal(err)
		}
		l, err := linkworker.OpenHitSpool(linkcmd.NewFlushLinkHits(tx, linkrepo.NewLinkRepo()), time.Hour, dir, 1)
		if err != nil {
			t.Fatal(err)
		}
		if errors.Is(step.wantErr, offline) {
			if !v.Enqueue(vital) || !e.Enqueue(event) {
				t.Fatal("enqueue rejected")
			}
			// 短链统计容量为 1，第二次命中仍须成功解析到目标地址。
			links := linkcmd.NewManageLinks(manager, nil, linkrepo.NewLinkRepo()).WithHitRecorder(l)
			for range 2 {
				got, err := links.HandleHitAndResolve(ctx, "spool", linkdomain.KindLink, "", "")
				if err != nil || got.TargetURL != "https://example.test/target" {
					t.Fatalf("redirect disrupted: %v %v", got, err)
				}
			}
			if l.Stats().Dropped != 1 || e.Stats().Dropped != 0 || v.Stats().Dropped != 0 {
				t.Fatal(v.Stats(), e.Stats(), l.Stats())
			}
		}
		for _, q := range []lane{v, e, l} {
			stats := q.Stats()
			if !stats.Persistent || stats.Pending != step.pending {
				t.Fatalf("%s: %+v", step.name, stats)
			}
			n, flushErr := q.FlushOnce(ctx)
			if step.wantErr != nil {
				if !errors.Is(flushErr, step.wantErr) || q.Stats().FlushFailures != 1 || q.Stats().Pending != 1 {
					t.Fatalf("%s: %+v err=%v", step.name, q.Stats(), flushErr)
				}
				expired, cancel := context.WithCancel(ctx)
				cancel()
				if err := q.Stop(expired); !errors.Is(err, context.Canceled) {
					t.Fatalf("%s: %v", stats.Name, err)
				}
			} else {
				if n != 0 || flushErr != nil || q.Stats().Pending != 0 {
					t.Fatalf("duplicate insert %s: n=%d err=%v", stats.Name, n, flushErr)
				}
				if err := q.Stop(ctx); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	var got [5]int
	err := pool.QueryRow(ctx, `SELECT
       (SELECT count(*) FROM ingest_web_vitals WHERE website_id=$1 AND id=$2),
       (SELECT count(*) FROM ingest_error_events WHERE website_id=$1 AND id=$3),
       (SELECT sum(occurrences) FROM ingest_error_issues WHERE website_id=$1),
       (SELECT count(*) FROM workspace_link_hits WHERE link_id=$4),
       (SELECT hit_count FROM workspace_links WHERE id=$4)`, site, vital.ID, event.ID, linkID).Scan(&got[0], &got[1], &got[2], &got[3], &got[4])
	if err != nil || got != [5]int{1, 1, 1, 1, 1} {
		t.Fatalf("vitals/errors/occurrences/hits/count = %v, err=%v", got, err)
	}
}
