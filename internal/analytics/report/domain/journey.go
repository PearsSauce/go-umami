package domain

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// JourneyConfig 定义用户路径流向（Journey）报表的受控参数。
type JourneyConfig struct {
	Steps     int
	StartPath string
	EndPath   string
	Limit     int
}

// JourneyEvent 表示仓储层按 (visit_id, created_at) 排序并去重连续同页刷新后的浏览投影。
type JourneyEvent struct {
	VisitID    uuid.UUID
	SessionSeq int32
	URLPath    string
}

// JourneyPathItem 表示一条聚合后的完整访问路径及其访问次/精确访客占比。
type JourneyPathItem struct {
	Steps     []string `json:"steps"`
	Visits    int64    `json:"visits"`
	Visitors  int64    `json:"visitors"`
	ShareRate float64  `json:"share_rate"`
}

// JourneyTransition 表示相邻步骤之间（step_index -> step_index+1）的流向边统计。
type JourneyTransition struct {
	StepIndex int    `json:"step_index"`
	From      string `json:"from"`
	To        string `json:"to"`
	Visits    int64  `json:"visits"`
	Visitors  int64  `json:"visitors"`
}

// JourneyResult 为路径流向报表完整响应本体。
type JourneyResult struct {
	ReportCoverage
	WebsiteID   uuid.UUID           `json:"website_id"`
	Steps       int                 `json:"steps"`
	StartPath   string              `json:"start_path,omitempty"`
	EndPath     string              `json:"end_path,omitempty"`
	TotalVisits int64               `json:"total_visits"`
	Paths       []JourneyPathItem   `json:"paths"`
	Transitions []JourneyTransition `json:"transitions"`
}

// ValidateJourneyConfig 校验路径深度（2..7 步）、起止路径长度与输出上限。
func ValidateJourneyConfig(in JourneyConfig) (JourneyConfig, error) {
	steps := in.Steps
	if steps == 0 {
		steps = 4
	}
	if steps < 2 || steps > 7 {
		return JourneyConfig{}, fmt.Errorf("%w: journey steps must be 2..7", ErrInvalidReportArg)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	startPath := strings.TrimSpace(in.StartPath)
	endPath := strings.TrimSpace(in.EndPath)
	if len(startPath) > 500 || len(endPath) > 500 {
		return JourneyConfig{}, fmt.Errorf("%w: journey anchor path exceeds 500 chars", ErrInvalidReportArg)
	}
	return JourneyConfig{
		Steps:     steps,
		StartPath: startPath,
		EndPath:   endPath,
		Limit:     limit,
	}, nil
}

// EvaluateJourney 在纯领域层基于按 visit_id 排序的页面序列聚合高频路径与逐层流转边。
func EvaluateJourney(websiteID uuid.UUID, cfg JourneyConfig, events []JourneyEvent) JourneyResult {
	type pathAgg struct {
		steps    []string
		visits   int64
		visitors map[int32]struct{}
	}
	type edgeKey struct {
		step int
		from string
		to   string
	}
	type edgeAgg struct {
		visits   int64
		visitors map[int32]struct{}
	}

	pathMap := make(map[string]*pathAgg)
	edgeMap := make(map[edgeKey]*edgeAgg)
	var totalVisits int64

	flushVisit := func(seq int32, raw []string) {
		if len(raw) == 0 {
			return
		}
		// 折叠连续重复刷新，保留真实页面跳转轨迹。
		collapsed := make([]string, 0, len(raw))
		for _, p := range raw {
			if len(collapsed) == 0 || collapsed[len(collapsed)-1] != p {
				collapsed = append(collapsed, p)
			}
		}
		sliced := sliceJourney(collapsed, cfg.StartPath, cfg.EndPath, cfg.Steps)
		if len(sliced) == 0 {
			return
		}

		totalVisits++
		key := strings.Join(sliced, "\x1f")
		pa, ok := pathMap[key]
		if !ok {
			copied := make([]string, len(sliced))
			copy(copied, sliced)
			pa = &pathAgg{steps: copied, visitors: make(map[int32]struct{})}
			pathMap[key] = pa
		}
		pa.visits++
		if seq > 0 {
			pa.visitors[seq] = struct{}{}
		}

		for i := 0; i < len(sliced)-1; i++ {
			ek := edgeKey{step: i, from: sliced[i], to: sliced[i+1]}
			ea, exists := edgeMap[ek]
			if !exists {
				ea = &edgeAgg{visitors: make(map[int32]struct{})}
				edgeMap[ek] = ea
			}
			ea.visits++
			if seq > 0 {
				ea.visitors[seq] = struct{}{}
			}
		}
	}

	var curVisit uuid.UUID
	var curSeq int32
	var curPaths []string
	for _, ev := range events {
		if curVisit != uuid.Nil && ev.VisitID != curVisit {
			flushVisit(curSeq, curPaths)
			curPaths = curPaths[:0]
		}
		curVisit = ev.VisitID
		curSeq = ev.SessionSeq
		curPaths = append(curPaths, ev.URLPath)
	}
	if curVisit != uuid.Nil {
		flushVisit(curSeq, curPaths)
	}

	paths := make([]JourneyPathItem, 0, len(pathMap))
	for _, pa := range pathMap {
		var share float64
		if totalVisits > 0 {
			share = round2(float64(pa.visits) * 100 / float64(totalVisits))
		}
		paths = append(paths, JourneyPathItem{
			Steps:     pa.steps,
			Visits:    pa.visits,
			Visitors:  int64(len(pa.visitors)),
			ShareRate: share,
		})
	}
	sort.Slice(paths, func(i, j int) bool {
		if paths[i].Visits != paths[j].Visits {
			return paths[i].Visits > paths[j].Visits
		}
		if paths[i].Visitors != paths[j].Visitors {
			return paths[i].Visitors > paths[j].Visitors
		}
		return strings.Join(paths[i].Steps, "->") < strings.Join(paths[j].Steps, "->")
	})
	if len(paths) > cfg.Limit {
		paths = paths[:cfg.Limit]
	}

	transitions := make([]JourneyTransition, 0, len(edgeMap))
	for ek, ea := range edgeMap {
		transitions = append(transitions, JourneyTransition{
			StepIndex: ek.step,
			From:      ek.from,
			To:        ek.to,
			Visits:    ea.visits,
			Visitors:  int64(len(ea.visitors)),
		})
	}
	sort.Slice(transitions, func(i, j int) bool {
		if transitions[i].StepIndex != transitions[j].StepIndex {
			return transitions[i].StepIndex < transitions[j].StepIndex
		}
		if transitions[i].Visits != transitions[j].Visits {
			return transitions[i].Visits > transitions[j].Visits
		}
		if transitions[i].From != transitions[j].From {
			return transitions[i].From < transitions[j].From
		}
		return transitions[i].To < transitions[j].To
	})
	if len(transitions) > 60 {
		transitions = transitions[:60]
	}

	return JourneyResult{
		ReportCoverage: ReportCoverage{Coverage: CoverageFull},
		WebsiteID:      websiteID,
		Steps:          cfg.Steps,
		StartPath:      cfg.StartPath,
		EndPath:        cfg.EndPath,
		TotalVisits:    totalVisits,
		Paths:          paths,
		Transitions:    transitions,
	}
}

func sliceJourney(seq []string, startPath, endPath string, maxSteps int) []string {
	sub := seq
	if startPath != "" {
		idx := -1
		for i, p := range sub {
			if p == startPath {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		sub = sub[idx:]
	}

	if endPath != "" {
		idx := -1
		for i, p := range sub {
			if p == endPath {
				idx = i
				if startPath != "" {
					break
				}
			}
		}
		if idx < 0 {
			return nil
		}
		sub = sub[:idx+1]
		if startPath == "" && len(sub) > maxSteps {
			// 仅指定终点路径时保留到达终点前的最后 maxSteps 步，回溯上游引导路径。
			sub = sub[len(sub)-maxSteps:]
		}
	}

	if len(sub) > maxSteps {
		sub = sub[:maxSteps]
	}
	return sub
}
