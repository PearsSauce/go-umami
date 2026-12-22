package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
)

// StepType 定义漏斗步骤匹配类型白名单。
type StepType string

const (
	StepTypePath  StepType = "path"
	StepTypeEvent StepType = "event"
)

// FunnelStep 表示多步漏斗中的单一步骤定义。
type FunnelStep struct {
	Type  StepType `json:"type"`
	Value string   `json:"value"`
}

// FunnelStepResult 表示单个漏斗步骤的精确去重访客数与转化率。
type FunnelStepResult struct {
	Step                  int      `json:"step"`
	Type                  StepType `json:"type"`
	Value                 string   `json:"value"`
	Visitors              int64    `json:"visitors"`
	Dropoff               int64    `json:"dropoff"`
	StepConversionRate    float64  `json:"step_conversion_rate"`
	OverallConversionRate float64  `json:"overall_conversion_rate"`
}

// FunnelResult 为多步漏斗分析完整响应本体。
type FunnelResult struct {
	ReportCoverage
	WebsiteID     uuid.UUID          `json:"website_id"`
	WindowMinutes int                `json:"window_minutes"`
	Steps         []FunnelStepResult `json:"steps"`
}

// ValidateFunnelSteps 校验漏斗步数（2..8 步）、类型白名单与匹配值非空，并返回供 SQL 预过滤的路径与事件名集合。
func ValidateFunnelSteps(steps []FunnelStep, windowMinutes int) (normalized []FunnelStep, paths []string, eventNames []string, window time.Duration, err error) {
	if len(steps) < 2 || len(steps) > 8 {
		return nil, nil, nil, 0, fmt.Errorf("%w: funnel requires 2..8 steps", ErrInvalidReportArg)
	}
	if windowMinutes <= 0 {
		windowMinutes = 60
	}
	if windowMinutes > 30*24*60 {
		return nil, nil, nil, 0, fmt.Errorf("%w: window_minutes must be <= 43200", ErrInvalidReportArg)
	}
	normalized = make([]FunnelStep, 0, len(steps))
	pathSeen := make(map[string]struct{})
	evSeen := make(map[string]struct{})
	for _, s := range steps {
		val := strings.TrimSpace(s.Value)
		if val == "" || len(val) > 500 {
			return nil, nil, nil, 0, fmt.Errorf("%w: step value length must be 1..500", ErrInvalidReportArg)
		}
		switch s.Type {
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
			return nil, nil, nil, 0, fmt.Errorf("%w: unsupported step type %q", ErrInvalidReportArg, s.Type)
		}
		normalized = append(normalized, FunnelStep{Type: s.Type, Value: val})
	}
	return normalized, paths, eventNames, time.Duration(windowMinutes) * time.Minute, nil
}

// EvaluateFunnel 按访客（session_seq）顺序流式执行严格有序窗口漏斗动态规划。
// 约束：输入事件必须已按 (session_seq ASC, created_at ASC) 排序；每个步骤维护达成该步的最大 t_1，
// 保证当访客多次触发首步时仍以最晚有效首步判定窗口约束（t_k - t_1 <= window），误差为 0。
func EvaluateFunnel(websiteID uuid.UUID, steps []FunnelStep, window time.Duration, events []FunnelEvent) FunnelResult {
	kCount := len(steps)
	counts := make([]int64, kCount)

	var curSeq int32
	hasCur := false
	reached := make([]bool, kCount)
	latestStart := make([]time.Time, kCount)

	flushVisitor := func() {
		if !hasCur {
			return
		}
		for i := 0; i < kCount; i++ {
			if reached[i] {
				counts[i]++
			}
			reached[i] = false
			latestStart[i] = time.Time{}
		}
	}

	for _, ev := range events {
		if !hasCur || ev.SessionSeq != curSeq {
			flushVisitor()
			curSeq = ev.SessionSeq
			hasCur = true
		}
		// 逆序更新步骤状态，确保单条事件不会在同一时刻推进多个连续步骤。
		for idx := kCount - 1; idx >= 0; idx-- {
			if !matchesStep(steps[idx], ev) {
				continue
			}
			if idx == 0 {
				reached[0] = true
				if ev.CreatedAt.After(latestStart[0]) {
					latestStart[0] = ev.CreatedAt
				}
				continue
			}
			if !reached[idx-1] {
				continue
			}
			if ev.CreatedAt.Sub(latestStart[idx-1]) <= window {
				if !reached[idx] || latestStart[idx-1].After(latestStart[idx]) {
					latestStart[idx] = latestStart[idx-1]
				}
				reached[idx] = true
			}
		}
	}
	flushVisitor()

	outSteps := make([]FunnelStepResult, kCount)
	base := counts[0]
	for i := 0; i < kCount; i++ {
		var dropoff int64
		var stepRate float64
		var overallRate float64
		if i == 0 {
			if base > 0 {
				stepRate = 100
				overallRate = 100
			}
		} else {
			prev := counts[i-1]
			dropoff = prev - counts[i]
			if prev > 0 {
				stepRate = round2(float64(counts[i]) * 100 / float64(prev))
			}
			if base > 0 {
				overallRate = round2(float64(counts[i]) * 100 / float64(base))
			}
		}
		outSteps[i] = FunnelStepResult{
			Step:                  i + 1,
			Type:                  steps[i].Type,
			Value:                 steps[i].Value,
			Visitors:              counts[i],
			Dropoff:               dropoff,
			StepConversionRate:    stepRate,
			OverallConversionRate: overallRate,
		}
	}

	return FunnelResult{
		ReportCoverage: ReportCoverage{Coverage: CoverageFull},
		WebsiteID:      websiteID,
		WindowMinutes:  int(window / time.Minute),
		Steps:          outSteps,
	}
}

func matchesStep(step FunnelStep, ev FunnelEvent) bool {
	if step.Type == StepTypePath {
		return ev.EventType == 1 && ev.URLPath == step.Value
	}
	return ev.EventType == 2 && ev.EventName == step.Value
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
