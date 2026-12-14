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

// AttributionItem 表示单一渠道的归因转化访客数与占比。
type AttributionItem struct {
	Channel     string  `json:"channel"`
	Conversions int64   `json:"conversions"`
	Share       float64 `json:"share"`
}

// AttributionResult 为首/末触点转化归因完整响应本体。
type AttributionResult struct {
	WebsiteID        uuid.UUID          `json:"website_id"`
	Model            AttributionModel   `json:"model"`
	Channel          AttributionChannel `json:"channel"`
	GoalType         StepType           `json:"goal_type"`
	GoalValue        string             `json:"goal_value"`
	LookbackDays     int                `json:"lookback_days"`
	TotalConversions int64              `json:"total_conversions"`
	Items            []AttributionItem  `json:"items"`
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
	lookback := time.Duration(lookbackDays) * 24 * time.Hour
	counts := make(map[string]int64)
	var total int64

	var curSeq int32
	hasCur := false
	var visitorEvents []AttributionEvent

	processVisitor := func() {
		if !hasCur || len(visitorEvents) == 0 {
			return
		}
		var conversionAt time.Time
		converted := false
		for _, ev := range visitorEvents {
			if ev.CreatedAt.Before(start) || !ev.CreatedAt.Before(end) {
				continue
			}
			if matchesGoal(goal, ev) {
				conversionAt = ev.CreatedAt
				converted = true
				break
			}
		}
		if !converted {
			return
		}
		minTouchAt := conversionAt.Add(-lookback)
		chosen := "(direct)"
		for _, ev := range visitorEvents {
			if ev.CreatedAt.Before(minTouchAt) {
				continue
			}
			if ev.CreatedAt.After(conversionAt) {
				break
			}
			ch := extractChannel(channel, ev)
			if ch == "" {
				continue
			}
			if model == AttributionFirstTouch {
				chosen = ch
				break
			}
			chosen = ch
		}
		counts[chosen]++
		total++
	}

	for _, ev := range events {
		if !hasCur || ev.SessionSeq != curSeq {
			processVisitor()
			curSeq = ev.SessionSeq
			hasCur = true
			visitorEvents = visitorEvents[:0]
		}
		visitorEvents = append(visitorEvents, ev)
	}
	processVisitor()

	items := make([]AttributionItem, 0, len(counts))
	for ch, cnt := range counts {
		var share float64
		if total > 0 {
			share = round2(float64(cnt) * 100 / float64(total))
		}
		items = append(items, AttributionItem{
			Channel:     ch,
			Conversions: cnt,
			Share:       share,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Conversions != items[j].Conversions {
			return items[i].Conversions > items[j].Conversions
		}
		return items[i].Channel < items[j].Channel
	})

	return AttributionResult{
		WebsiteID:        websiteID,
		Model:            model,
		Channel:          channel,
		GoalType:         goal.Type,
		GoalValue:        goal.Value,
		LookbackDays:     lookbackDays,
		TotalConversions: total,
		Items:            items,
	}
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
