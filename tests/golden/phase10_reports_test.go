package golden_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	fxapp "umami-go/cmd/fx"
	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	eventdomain "umami-go/internal/ingest/event/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
)

func TestPhase10AttributionAfterPurgePG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	ctx := t.Context()
	start := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	session := uuid.New()
	var batch []eventdomain.NormalizedEvent
	for _, e := range []struct {
		day          int
		path, source string
	}{{-9, "/arrival", "ads"}, {0, "/checkout", ""}} {
		at := start.AddDate(0, 0, e.day)
		batch = append(batch, eventdomain.NormalizedEvent{WebsiteID: f.site, EventID: uuid.New(), EventType: eventdomain.EventTypePageview, CreatedAt: at, SessionID: session, VisitID: eventdomain.DeriveVisitID(session, at), SaltPeriod: start.AddDate(0, 0, -9), URLPath: e.path, UTMSource: e.source})
	}
	if n, err := f.flush.Handle(ctx, batch); err != nil || n != 2 {
		t.Fatalf("flush=%d err=%v", n, err)
	}
	rollRetentionEvents(t, f, 2)
	access := fxapp.NewReportWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo())
	repo := reportrepo.NewReportRepo()
	input := reportquery.RunAttributionInput{WebsiteID: f.site, PrincipalID: f.uid, Start: start, End: start.Add(time.Hour), Channel: reportdomain.ChannelUTMSource, GoalType: reportdomain.StepTypePath, GoalValue: "/checkout", LookbackDays: 30}
	run := func(r reportdomain.Repository) reportdomain.AttributionResult {
		t.Helper()
		out, err := reportquery.NewRunAttribution(f.tx, f.tx, access, r).Handle(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	cutoff := start.AddDate(0, 0, -7)
	// 读完水位后由独立事务清理广告触点，当前副本快照仍应保留原始归因。
	before := run(retentionPurgeAfterBounds{Repository: repo, purge: func() {
		purged, err := f.purge.RunRetentionPurge(ctx, historyPolicy(cutoff))
		if err != nil || purged.EventsDeleted != 1 {
			t.Fatalf("purge=%+v err=%v", purged, err)
		}
	}})
	assertAttrCounts(t, "before", before, 1, map[string]int64{"ads": 1})
	if before.Coverage != "full" || before.LookbackCoverage != "full" || before.UnknownConversions != 0 || before.Items[0].SourceStatus != "known" {
		t.Fatalf("before purge %+v", before)
	}
	for _, m := range []reportdomain.AttributionModel{reportdomain.AttributionFirstTouch, reportdomain.AttributionLastTouch} {
		input.Model = m
		after := run(repo)
		assertAttrCounts(t, "after", after, 1, map[string]int64{"(unknown)": 1})
		if after.Coverage != "full" || after.LookbackCoverage != "history_gap" || after.UnknownConversions != 1 || after.Items[0].SourceStatus != "unknown" ||
			after.DetailAvailableSince == nil || !after.DetailAvailableSince.Equal(cutoff) {
			t.Fatalf("after purge %+v", after)
		}
	}
	// 将窗口缩短到恰好覆盖完整明细，真实的无来源访问才可认定为直接访问。
	input.LookbackDays = 7
	direct := run(repo)
	assertAttrCounts(t, "complete lookback", direct, 1, map[string]int64{"(direct)": 1})
	if direct.LookbackCoverage != "full" || direct.Items[0].SourceStatus != "direct" || direct.UnknownConversions != 0 {
		t.Fatalf("direct %+v", direct)
	}
}

func TestPhase10DetailWindowGapPG18(t *testing.T) {
	f := newHistoryFixture(t, "UTC")
	ctx := t.Context()
	start := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	cutoff := start.Add(time.Hour)
	f.add(t, start, uuid.New())
	f.add(t, cutoff, uuid.New())
	rollRetentionEvents(t, f, 2)
	purged, err := f.purge.RunRetentionPurge(ctx, historyPolicy(cutoff))
	if err != nil || purged.EventsDeleted != 1 {
		t.Fatalf("purge=%+v err=%v", purged, err)
	}
	access := fxapp.NewReportWebsiteAccessAdapter(websiterepo.NewWebsiteRepo(), teamrepo.NewTeamRepo())
	repo := reportrepo.NewReportRepo()
	for _, tc := range []struct {
		label    string
		from, to time.Time
		gap      bool
	}{
		{"fully expired", start, cutoff, true},
		{"partially expired", start, cutoff.Add(time.Hour), true},
		{"inclusive boundary", cutoff, cutoff.Add(time.Hour), false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			funnel, err := reportquery.NewRunFunnel(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunFunnelInput{
				WebsiteID: f.site, PrincipalID: f.uid, Start: tc.from, End: tc.to, Steps: []reportdomain.FunnelStep{{Type: "path", Value: "/history"}, {Type: "path", Value: "/pay"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			attr, err := reportquery.NewRunAttribution(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunAttributionInput{
				WebsiteID: f.site, PrincipalID: f.uid, Start: tc.from, End: tc.to, GoalType: "path", GoalValue: "/history",
			})
			if err != nil {
				t.Fatal(err)
			}
			goals, err := reportquery.NewRunGoals(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunGoalsInput{
				WebsiteID: f.site, PrincipalID: f.uid, Start: tc.from, End: tc.to, Goals: []reportdomain.GoalSpec{{Type: "path", Value: "/history"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			journey, err := reportquery.NewRunJourney(f.tx, f.tx, access, repo).Handle(ctx, reportquery.RunJourneyInput{
				WebsiteID: f.site, PrincipalID: f.uid, Start: tc.from, End: tc.to,
			})
			if err != nil {
				t.Fatal(err)
			}
			want := "full"
			if tc.gap {
				want = "history_gap"
			}
			for _, coverage := range []reportdomain.ReportCoverage{funnel.ReportCoverage, attr.ReportCoverage, goals.ReportCoverage, journey.ReportCoverage} {
				if coverage.Coverage != want || coverage.DetailAvailableSince == nil || !coverage.DetailAvailableSince.Equal(cutoff) {
					t.Fatalf("bad coverage %+v", coverage)
				}
			}
			if tc.gap {
				if funnel.Steps == nil || attr.Items == nil || goals.Goals == nil || journey.Paths == nil || journey.Transitions == nil ||
					len(funnel.Steps)+len(attr.Items)+len(goals.Goals)+len(journey.Paths)+len(journey.Transitions) != 0 {
					t.Fatalf("partial data leaked %+v %+v %+v %+v", funnel, attr, goals, journey)
				}
			} else if len(funnel.Steps) != 2 || funnel.Steps[0].Visitors != 1 || attr.TotalConversions != 1 || goals.TotalVisitors != 1 || journey.TotalVisits != 1 {
				t.Fatalf("incomplete data at boundary %+v %+v %+v %+v", funnel, attr, goals, journey)
			}
		})
	}
}
