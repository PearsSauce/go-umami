package domain

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// GoalSpec 定义单个转化目标匹配规格（支持页面路径或自定义事件名）。
type GoalSpec struct {
	Name  string   `json:"name"`
	Type  StepType `json:"type"`
	Value string   `json:"value"`
}

// GoalCountRow 为仓储层按 (event_type, match_value) 聚合返回的原始计数行。
type GoalCountRow struct {
	EventType   int16
	MatchValue  string
	Completions int64
	Visitors    int64
}

// GoalMetric 表示单个转化目标的达成次数、精确去重访客数与全站转化率。
type GoalMetric struct {
	Name           string   `json:"name"`
	Type           StepType `json:"type"`
	Value          string   `json:"value"`
	Completions    int64    `json:"completions"`
	Visitors       int64    `json:"visitors"`
	ConversionRate float64  `json:"conversion_rate"`
}

// GoalsResult 承载多目标转化评估完整响应。
type GoalsResult struct {
	ReportCoverage
	WebsiteID     uuid.UUID    `json:"website_id"`
	TotalVisitors int64        `json:"total_visitors"`
	Goals         []GoalMetric `json:"goals"`
}

// ValidateGoals 校验转化目标清单（1..20 个）、匹配类型白名单与目标值长度，并返回供 SQL 预过滤的路径与事件名集合。
func ValidateGoals(specs []GoalSpec) (normalized []GoalSpec, paths []string, eventNames []string, err error) {
	if len(specs) < 1 || len(specs) > 20 {
		return nil, nil, nil, fmt.Errorf("%w: goals requires 1..20 items", ErrInvalidReportArg)
	}
	normalized = make([]GoalSpec, 0, len(specs))
	pathSeen := make(map[string]struct{})
	evSeen := make(map[string]struct{})

	for _, g := range specs {
		val := strings.TrimSpace(g.Value)
		if val == "" || len(val) > 500 {
			return nil, nil, nil, fmt.Errorf("%w: goal value length must be 1..500", ErrInvalidReportArg)
		}
		name := strings.TrimSpace(g.Name)
		if name == "" {
			name = val
		}
		if len(name) > 100 {
			name = name[:100]
		}
		switch g.Type {
		case StepTypePath:
			if _, ok := pathSeen[val]; !ok {
				pathSeen[val] = struct{}{}
				paths = append(paths, val)
			}
		case StepTypeEvent:
			if _, ok := evSeen[val]; !ok {
				evSeen[val] = struct{}{}
				eventNames = append(eventNames, val)
			}
		default:
			return nil, nil, nil, fmt.Errorf("%w: unsupported goal type %q", ErrInvalidReportArg, g.Type)
		}
		normalized = append(normalized, GoalSpec{
			Name:  name,
			Type:  g.Type,
			Value: val,
		})
	}
	return normalized, paths, eventNames, nil
}

// EvaluateGoals 在纯领域层拼装各目标精确达成指标与转化率，保持与输入目标顺序一致。
func EvaluateGoals(websiteID uuid.UUID, totalVisitors int64, specs []GoalSpec, rows []GoalCountRow) GoalsResult {
	type key struct {
		et  int16
		val string
	}
	index := make(map[key]GoalCountRow, len(rows))
	for _, r := range rows {
		index[key{et: r.EventType, val: r.MatchValue}] = r
	}

	out := make([]GoalMetric, 0, len(specs))
	for _, g := range specs {
		et := int16(1)
		if g.Type == StepTypeEvent {
			et = 2
		}
		matched := index[key{et: et, val: g.Value}]
		var rate float64
		if totalVisitors > 0 && matched.Visitors > 0 {
			rate = round2(float64(matched.Visitors) * 100 / float64(totalVisitors))
		}
		out = append(out, GoalMetric{
			Name:           g.Name,
			Type:           g.Type,
			Value:          g.Value,
			Completions:    matched.Completions,
			Visitors:       matched.Visitors,
			ConversionRate: rate,
		})
	}
	return GoalsResult{
		ReportCoverage: ReportCoverage{Coverage: CoverageFull},
		WebsiteID:      websiteID,
		TotalVisitors:  totalVisitors,
		Goals:          out,
	}
}
