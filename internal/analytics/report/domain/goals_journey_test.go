package domain

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidateAndEvaluateGoals(t *testing.T) {
	specs, paths, evs, err := ValidateGoals([]GoalSpec{
		{Name: "定价页访问", Type: StepTypePath, Value: "/pricing"},
		{Type: StepTypeEvent, Value: "signup"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(paths) != 1 || paths[0] != "/pricing" || len(evs) != 1 || evs[0] != "signup" {
		t.Fatalf("unexpected prefilter sets: paths=%v evs=%v", paths, evs)
	}

	res := EvaluateGoals(uuid.New(), 20, specs, []GoalCountRow{
		{EventType: 1, MatchValue: "/pricing", Completions: 15, Visitors: 10},
		{EventType: 2, MatchValue: "signup", Completions: 5, Visitors: 5},
	})
	if res.TotalVisitors != 20 || len(res.Goals) != 2 {
		t.Fatalf("unexpected goals result: %+v", res)
	}
	if res.Goals[0].ConversionRate != 50 || res.Goals[1].Name != "signup" || res.Goals[1].ConversionRate != 25 {
		t.Fatalf("unexpected goal conversion rates: %+v", res.Goals)
	}
}

func TestEvaluateJourney_CollapseAnchorAndTransitions(t *testing.T) {
	v1 := uuid.New()
	v2 := uuid.New()
	v3 := uuid.New()

	events := []JourneyEvent{
		// v1: / -> / (reload collapsed) -> /pricing -> /signup
		{VisitID: v1, SessionSeq: 1, URLPath: "/"},
		{VisitID: v1, SessionSeq: 1, URLPath: "/"},
		{VisitID: v1, SessionSeq: 1, URLPath: "/pricing"},
		{VisitID: v1, SessionSeq: 1, URLPath: "/signup"},
		// v2: same visitor returning in second visit: / -> /pricing -> /signup
		{VisitID: v2, SessionSeq: 1, URLPath: "/"},
		{VisitID: v2, SessionSeq: 1, URLPath: "/pricing"},
		{VisitID: v2, SessionSeq: 1, URLPath: "/signup"},
		// v3: /docs -> /pricing -> /checkout
		{VisitID: v3, SessionSeq: 2, URLPath: "/docs"},
		{VisitID: v3, SessionSeq: 2, URLPath: "/pricing"},
		{VisitID: v3, SessionSeq: 2, URLPath: "/checkout"},
	}

	cfg, err := ValidateJourneyConfig(JourneyConfig{Steps: 4, StartPath: "/"})
	if err != nil {
		t.Fatalf("validate journey config failed: %v", err)
	}
	res := EvaluateJourney(uuid.New(), cfg, events)
	if res.TotalVisits != 2 || len(res.Paths) != 1 {
		t.Fatalf("expected 2 visits and 1 path starting from /, got %+v", res)
	}
	// 两次访问同一访客 session_seq=1，Visits=2 而精确去重 Visitors=1。
	if res.Paths[0].Visits != 2 || res.Paths[0].Visitors != 1 || len(res.Paths[0].Steps) != 3 {
		t.Fatalf("unexpected path stats: %+v", res.Paths[0])
	}
	if len(res.Transitions) != 2 || res.Transitions[0].From != "/" || res.Transitions[0].To != "/pricing" {
		t.Fatalf("unexpected transitions: %+v", res.Transitions)
	}

	// 仅指定终点路径 /checkout 时回溯上游。
	endCfg, _ := ValidateJourneyConfig(JourneyConfig{Steps: 3, EndPath: "/checkout"})
	endRes := EvaluateJourney(uuid.New(), endCfg, events)
	if endRes.TotalVisits != 1 || len(endRes.Paths) != 1 || endRes.Paths[0].Steps[0] != "/docs" {
		t.Fatalf("unexpected end-anchored journey: %+v", endRes)
	}
}
