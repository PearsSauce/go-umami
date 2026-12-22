package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AttributionModel 定义转化归因模型白名单。
type AttributionModel string

const (
	AttributionFirstTouch AttributionModel = "first_touch"
	AttributionLastTouch  AttributionModel = "last_touch"
)

// AttributionChannel 定义归因渠道维度白名单。
type AttributionChannel string

const (
	ChannelReferrer  AttributionChannel = "referrer_domain"
	ChannelUTMSource AttributionChannel = "utm_source"
)

// 来源名称来自用户输入。状态单独参与分组，避免真实渠道名与系统占位符冲突。
const (
	SourceKnown   = "known"
	SourceDirect  = "direct"
	SourceUnknown = "unknown"
)

type channelKey struct {
	name   string
	status string
}

// AttributionItem 表示单一渠道的归因转化访客数与占比。
type AttributionItem struct {
	SourceStatus string  `json:"source_status"`
	Channel      string  `json:"channel"`
	Conversions  int64   `json:"conversions"`
	Share        float64 `json:"share"`
}

// AttributionResult 为首/末触点转化归因完整响应本体。
type AttributionResult struct {
	ReportCoverage
	LookbackCoverage   string             `json:"lookback_coverage"`
	UnknownConversions int64              `json:"unknown_conversions"`
	WebsiteID          uuid.UUID          `json:"website_id"`
	Model              AttributionModel   `json:"model"`
	Channel            AttributionChannel `json:"channel"`
	GoalType           StepType           `json:"goal_type"`
	GoalValue          string             `json:"goal_value"`
	LookbackDays       int                `json:"lookback_days"`
	TotalConversions   int64              `json:"total_conversions"`
	Items              []AttributionItem  `json:"items"`
}

// ValidateAttributionParams 校验归因模型、渠道维度、转化目标与回溯天窗（1..90 天）。
func ValidateAttributionParams(
	model AttributionModel,
	channel AttributionChannel,
	goalType StepType,
	goalValue string,
	lookbackDays int,
) (AttributionModel, AttributionChannel, FunnelStep, int, error) {
	if model == "" {
		model = AttributionFirstTouch
	}
	if model != AttributionFirstTouch && model != AttributionLastTouch {
		return "", "", FunnelStep{}, 0, fmt.Errorf("%w: unsupported attribution model %q", ErrInvalidReportArg, model)
	}
	if channel == "" {
		channel = ChannelReferrer
	}
	if channel != ChannelReferrer && channel != ChannelUTMSource {
		return "", "", FunnelStep{}, 0, fmt.Errorf("%w: unsupported attribution channel %q", ErrInvalidReportArg, channel)
	}
	val := strings.TrimSpace(goalValue)
	if val == "" || len(val) > 500 {
		return "", "", FunnelStep{}, 0, fmt.Errorf("%w: goal_value length must be 1..500", ErrInvalidReportArg)
	}
	if goalType != StepTypePath && goalType != StepTypeEvent {
		return "", "", FunnelStep{}, 0, fmt.Errorf("%w: unsupported goal_type %q", ErrInvalidReportArg, goalType)
	}
	if lookbackDays <= 0 {
		lookbackDays = 30
	}
	if lookbackDays > 90 {
		return "", "", FunnelStep{}, 0, fmt.Errorf("%w: lookback_days must be 1..90", ErrInvalidReportArg)
	}
	return model, channel, FunnelStep{Type: goalType, Value: val}, lookbackDays, nil
}

// ComputeAttribution 对窗口 [start, end) 内完成目标转化的独立访客执行精确首触点或末触点归因。
// 约束：输入事件必须已按 (session_seq ASC, created_at ASC) 排序；
// 若访客在回溯窗 [conversionAt - lookback, conversionAt] 内无非空渠道触点，则归入 "(direct)"。
func ComputeAttribution(
	websiteID uuid.UUID,
	model AttributionModel,
	channel AttributionChannel,
	goal FunnelStep,
	start, end time.Time,
	lookbackDays int,
	events []AttributionEvent,
) AttributionResult {
	return ComputeAttributionWithCoverage(websiteID, model, channel, goal, start, end, lookbackDays, events, ReportCoverage{Coverage: CoverageFull})
}

// ComputeAttributionWithCoverage 按每个访客实际转化时刻核对回溯范围，不能将窗口前部的历史缺口扩至全部转化。
func ComputeAttributionWithCoverage(
	websiteID uuid.UUID,
	model AttributionModel,
	channel AttributionChannel,
	goal FunnelStep,
	start, end time.Time,
	lookbackDays int,
	events []AttributionEvent,
	coverage ReportCoverage,
) AttributionResult {
	lookback := time.Duration(lookbackDays) * 24 * time.Hour
	out := AttributionResult{
		ReportCoverage:   coverage,
		LookbackCoverage: CoverageFull,
		WebsiteID:        websiteID,
		Model:            model,
		Channel:          channel,
		GoalType:         goal.Type,
		GoalValue:        goal.Value,
		LookbackDays:     lookbackDays,
		Items:            []AttributionItem{},
	}
	if coverage.Coverage == CoverageHistoryGap {
		out.LookbackCoverage = CoverageHistoryGap
		return out
	}
	cutoff := coverage.DetailAvailableSince
	if cutoff != nil && start.Add(-lookback).Before(*cutoff) {
		out.LookbackCoverage = CoverageHistoryGap
	}

	counts := make(map[channelKey]int64)
	// 仓储按访客、事件时间排序，直接处理切片中的连续分组即可，不再复制每位访客的全部访问。
	for len(events) > 0 {
		i := 1
		for i < len(events) && events[i].SessionSeq == events[0].SessionSeq {
			i++
		}
		visitor := events[:i]
		events = events[i:]
		for _, ev := range visitor {
			if ev.CreatedAt.Before(start) || !ev.CreatedAt.Before(end) || !matchesGoal(goal, ev) {
				continue
			}
			key := selectTouch(visitor, model, channel, ev.CreatedAt.Add(-lookback), ev.CreatedAt, cutoff)
			if key.status == SourceUnknown {
				out.UnknownConversions++
			}
			counts[key]++
			out.TotalConversions++
			break
		}
	}

	for ch, cnt := range counts {
		out.Items = append(out.Items, AttributionItem{
			Channel:      ch.name,
			SourceStatus: ch.status,
			Conversions:  cnt,
			Share:        round2(float64(cnt) * 100 / float64(out.TotalConversions)),
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		left, right := out.Items[i], out.Items[j]
		if left.Conversions != right.Conversions {
			return left.Conversions > right.Conversions
		}
		if left.Channel != right.Channel {
			return left.Channel < right.Channel
		}
		return left.SourceStatus < right.SourceStatus
	})
	return out
}

func selectTouch(events []AttributionEvent, model AttributionModel, channel AttributionChannel, minTouch, conversion time.Time, cutoff *time.Time) channelKey {
	chosen := channelKey{"(direct)", SourceDirect}
	if cutoff != nil && minTouch.Before(*cutoff) {
		// 缺失的早期记录可能改变首个来源。末触点只有在完整边界之后存在可见来源时仍然可证。
		chosen = channelKey{"(unknown)", SourceUnknown}
		if model == AttributionFirstTouch {
			return chosen
		}
		minTouch = *cutoff
	}
	for _, ev := range events {
		if ev.CreatedAt.Before(minTouch) {
			continue
		}
		if ev.CreatedAt.After(conversion) {
			break
		}
		if source := extractChannel(channel, ev); source != "" {
			chosen = channelKey{source, SourceKnown}
			if model == AttributionFirstTouch {
				break
			}
		}
	}
	return chosen
}

func matchesGoal(goal FunnelStep, ev AttributionEvent) bool {
	if goal.Type == StepTypePath {
		return ev.EventType == 1 && ev.URLPath == goal.Value
	}
	return ev.EventType == 2 && ev.EventName == goal.Value
}

func extractChannel(channel AttributionChannel, ev AttributionEvent) string {
	if channel == ChannelUTMSource {
		return strings.TrimSpace(ev.UTMSource)
	}
	return strings.TrimSpace(ev.ReferrerDomain)
}
