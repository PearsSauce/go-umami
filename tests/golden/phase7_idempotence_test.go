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
	linkcmd "umami-go/internal/workspace/link/application/command"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	"umami-go/shared/infrastructure/database"
)

var errCommitReplyLost = errors.New("commit reply lost")

type lostReplyManager struct{ database.TransactionManager }

func (m lostReplyManager) Begin(ctx context.Context) (database.Transaction, error) {
	tx, err := m.TransactionManager.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return lostReplyTransaction{tx}, nil
}

type lostReplyTransaction struct{ database.Transaction }

func (tx lostReplyTransaction) Commit(ctx context.Context) error {
	if err := tx.Transaction.Commit(ctx); err != nil {
		return err
	}
	return errCommitReplyLost
}

// 已成功提交但客户端丢失响应时，原批重试不得改写已处理的记录或再次累计。
func TestPhase7SpoolReplayPG18(t *testing.T) {
	pool, manager, cleanup := openP0TestSchema(t, "p7_spools")
	defer cleanup()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	wRepo := websiterepo.NewWebsiteRepo()
	owner, site := seedP0UserAndSite(t, ctx, manager, userrepo.NewUserRepo(), wRepo, "replay", "replay.example.com", "UTC")
	linkID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO workspace_links (id, website_id, kind, name, slug, created_by, created_at, updated_at)
        VALUES ($1,$2,'pixel','p','replay',$3,NOW(),NOW())`, linkID, site, owner); err != nil {
		t.Fatal(err)
	}
	var vitals []vitalsdomain.VitalRecord
	var events []teledomain.ErrorRecord
	var hits []linkdomain.LinkHit
	now := time.Now().UTC()
	for i := range 16 {
		ts := now.Add(time.Duration(i) * time.Second)
		fp := "f"
		if i >= 11 && i%2 == 1 {
			fp = "concurrent"
		}
		vitals = append(vitals, vitalsdomain.VitalRecord{
			ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), CreatedAt: ts,
			MetricName: "LCP", Rating: "good", MetricValue: 200,
		})
		events = append(events, teledomain.ErrorRecord{
			ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), OccurredAt: ts,
			Fingerprint: fp, Name: "Error", Message: "message", URLPath: "/path", Metadata: []byte(`{"ok":true}`),
		})
		hits = append(hits, linkdomain.LinkHit{ID: uuid.New(), WebsiteID: site, LinkID: linkID, CreatedAt: ts})
	}
	check := func(t *testing.T, run func(database.TransactionManager, []int) (int, error), snapshot func() (int, int, string, error), afterCommit func()) {
		t.Helper()
		first := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
		if _, err := run(lostReplyManager{manager}, first); !errors.Is(err, errCommitReplyLost) {
			t.Fatalf("expected lost commit reply, got %v", err)
		}
		if afterCommit != nil {
			afterCommit()
		}
		n, total, before, err := snapshot()
		if err != nil || n != 10 || total != 10 {
			t.Fatalf("after commit rows=%d total=%d err=%v", n, total, err)
		}
		if flushed, err := run(manager, first); err != nil || flushed != 0 {
			t.Fatalf("replay net=%d err=%v", flushed, err)
		}
		n, total, after, err := snapshot()
		if err != nil || n != 10 || total != 10 || before != after {
			t.Fatalf("replay rows=%d total=%d xmin %s -> %s err=%v", n, total, before, after, err)
		}
		if flushed, err := run(manager, []int{9, 10, 10}); err != nil || flushed != 1 {
			t.Fatalf("mixed net=%d err=%v", flushed, err)
		}
		n, total, _, err = snapshot()
		if err != nil || n != 11 || total != 11 {
			t.Fatalf("mixed rows=%d total=%d err=%v", n, total, err)
		}
		// 两个副本对相交批次逆序上报，覆盖相同新问题的并发建档与已存在问题的并发递增。
		type result struct {
			written int
			err     error
		}
		results := make(chan result, 2)
		for _, indices := range [][]int{{11, 12, 13, 14}, {15, 14, 13, 12}} {
			go func() {
				written, runErr := run(manager, indices)
				results <- result{written, runErr}
			}()
		}
		a, b := <-results, <-results
		if a.err != nil || b.err != nil || a.written+b.written != 5 {
			t.Fatalf("concurrent net=%d errors=%v, %v", a.written+b.written, a.err, b.err)
		}
		n, total, _, err = snapshot()
		if err != nil || n != 16 || total != 16 {
			t.Fatalf("concurrent rows=%d total=%d err=%v", n, total, err)
		}
	}
	snapshot := func(query string) func() (int, int, string, error) {
		return func() (int, int, string, error) {
			var n, total int
			var version string
			err := pool.QueryRow(ctx, query, site).Scan(&n, &total, &version)
			return n, total, version, err
		}
	}
	t.Run("vitals", func(t *testing.T) {
		check(t, func(m database.TransactionManager, indices []int) (int, error) {
			var batch []vitalsdomain.VitalRecord
			for _, i := range indices {
				batch = append(batch, vitals[i])
			}
			return vitalscmd.NewFlushVitals(m, vitalsrepo.NewVitalsRepo(), wRepo).Handle(ctx, batch)
		}, snapshot(`SELECT count(*), count(DISTINCT id), string_agg(xmin::text, ',' ORDER BY id)
			FROM ingest_web_vitals WHERE website_id=$1`), nil)
	})
	t.Run("telemetry", func(t *testing.T) {
		check(t, func(m database.TransactionManager, indices []int) (int, error) {
			var batch []teledomain.ErrorRecord
			for _, i := range indices {
				batch = append(batch, events[i])
			}
			return telecmd.NewFlushTelemetry(m, telerepo.NewTelemetryRepo(), wRepo).Handle(ctx, batch)
		}, snapshot(`SELECT (SELECT count(*) FROM ingest_error_events WHERE website_id=$1),
			sum(occurrences)::bigint, string_agg(xmin::text, ',' ORDER BY id)
			FROM ingest_error_issues WHERE website_id=$1`), func() {
			if _, err := pool.Exec(ctx, `UPDATE ingest_error_issues SET status='resolved' WHERE website_id=$1`, site); err != nil {
				t.Fatal(err)
			}
		})
		var status string
		var count int
		if err := pool.QueryRow(ctx, `SELECT status, occurrences FROM ingest_error_issues WHERE website_id=$1 AND fingerprint='f'`, site).Scan(&status, &count); err != nil || status != "open" || count != 13 {
			t.Fatalf("fresh sample should reopen issue, status=%s count=%d err=%v", status, count, err)
		}
	})
	t.Run("links", func(t *testing.T) {
		check(t, func(m database.TransactionManager, indices []int) (int, error) {
			var batch []linkdomain.LinkHit
			for _, i := range indices {
				batch = append(batch, hits[i])
			}
			return linkcmd.NewFlushLinkHits(m, linkrepo.NewLinkRepo()).Handle(ctx, batch)
		}, snapshot(`SELECT (SELECT count(*) FROM workspace_link_hits WHERE website_id=$1),
			hit_count, xmin::text FROM workspace_links WHERE website_id=$1`), nil)
	})
}

// 问题建档与写入明细分属两条语句。坏样本触发整批回滚及二分重放后，不能残留无明细的问题。
func TestPhase7TelemetryBatchRollbackPG18(t *testing.T) {
	pool, manager, cleanup := openP0TestSchema(t, "p7_bad_sample")
	defer cleanup()
	ctx := t.Context()
	wRepo := websiterepo.NewWebsiteRepo()
	_, site := seedP0UserAndSite(t, ctx, manager, userrepo.NewUserRepo(), wRepo, "rollback", "rollback.example.com", "UTC")
	queue := teleworker.NewSpool(telecmd.NewFlushTelemetry(manager, telerepo.NewTelemetryRepo(), wRepo), time.Hour)
	for i := range 3 {
		rec := teledomain.ErrorRecord{
			ID: uuid.New(), WebsiteID: site, SessionID: uuid.New(), OccurredAt: time.Now().UTC(),
			Fingerprint: "valid", Name: "Error", Message: "valid",
		}
		if i == 1 {
			rec.Fingerprint = "bad-metadata"
			rec.Metadata = []byte("{")
		}
		if !queue.Enqueue(rec) {
			t.Fatal("failed to enqueue")
		}
	}
	if n, err := queue.FlushOnce(ctx); err != nil || n != 2 || queue.PendingCount() != 0 || queue.RejectedCount() != 1 {
		t.Fatalf("flush n=%d pending=%d rejected=%d err=%v", n, queue.PendingCount(), queue.RejectedCount(), err)
	}
	var issues, occurrences, events int
	err := pool.QueryRow(ctx, `SELECT COUNT(*), SUM(occurrences)::bigint,
		(SELECT COUNT(*) FROM ingest_error_events WHERE website_id=$1)
		FROM ingest_error_issues WHERE website_id=$1`, site).Scan(&issues, &occurrences, &events)
	if err != nil || issues != 1 || occurrences != 2 || events != 2 {
		t.Fatalf("issues=%d occurrences=%d events=%d err=%v", issues, occurrences, events, err)
	}
}
