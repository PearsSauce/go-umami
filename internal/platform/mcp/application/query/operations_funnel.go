package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	mcpdomain "umami-go/internal/platform/mcp/domain"
	"umami-go/shared/infrastructure/http/auth"
)

type CampaignLinksInput struct {
	WebsiteID string `json:"website_id" jsonschema:"Target website UUID"`
	Kind      string `json:"kind,omitempty" jsonschema:"Filter kind: all (default), link (short links /q/:slug), or pixel (tracking pixels /p/:slug)"`
	LinkID    string `json:"link_id,omitempty" jsonschema:"Optional specific link UUID to include recent 30 hit summaries"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum links to return (default 50, max 100)"`
}

type CampaignLinkOutput struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	TargetURL   string  `json:"target_url,omitempty"`
	Enabled     bool    `json:"enabled"`
	HitCount    int64   `json:"hit_count"`
	HitSharePct float64 `json:"hit_share_pct"`
	CreatedAt   string  `json:"created_at"`
}

type CampaignLinkHitOutput struct {
	ReferrerDomain string `json:"referrer_domain,omitempty"`
	Browser        string `json:"browser,omitempty"`
	OS             string `json:"os,omitempty"`
	Device         string `json:"device,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type CampaignLinksOutput struct {
	WebsiteID           string                  `json:"website_id"`
	TotalLinks          int                     `json:"total_links"`
	TotalHits           int64                   `json:"total_hits"`
	Links               []CampaignLinkOutput    `json:"links"`
	SelectedLinkHits    []CampaignLinkHitOutput `json:"selected_link_hits,omitempty"`
	UntrustedDataNotice string                  `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetCampaignLinks(ctx context.Context, p auth.Principal, in CampaignLinksInput) (CampaignLinksOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return CampaignLinksOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return CampaignLinksOutput{}, err
	}
	limit := clampInt(in.Limit, defaultListLimit, 1, maxListLimit)
	raw, err := s.reader.ListCampaignLinks(ctx, p.ID, websiteID, in.Kind)
	if err != nil {
		return CampaignLinksOutput{}, err
	}

	sort.Slice(raw, func(i, j int) bool {
		if raw[i].HitCount != raw[j].HitCount {
			return raw[i].HitCount > raw[j].HitCount
		}
		return raw[i].UpdatedAt.After(raw[j].UpdatedAt)
	})

	var totalHits int64
	for _, item := range raw {
		totalHits += item.HitCount
	}
	links := make([]CampaignLinkOutput, 0, min(len(raw), limit))
	for i, item := range raw {
		if i >= limit {
			break
		}
		share := 0.0
		if totalHits > 0 {
			share = mcpdomain.Round2(float64(item.HitCount) * 100 / float64(totalHits))
		}
		links = append(links, CampaignLinkOutput{
			ID:          item.ID.String(),
			Kind:        item.Kind,
			Name:        mcpdomain.SanitizeExternalText(item.Name, 120),
			Slug:        item.Slug,
			TargetURL:   mcpdomain.SanitizeExternalText(item.TargetURL, 240),
			Enabled:     item.Enabled,
			HitCount:    item.HitCount,
			HitSharePct: share,
			CreatedAt:   item.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	out := CampaignLinksOutput{
		WebsiteID:           websiteID.String(),
		TotalLinks:          len(raw),
		TotalHits:           totalHits,
		Links:               links,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}

	if strings.TrimSpace(in.LinkID) != "" {
		linkID, lErr := uuid.Parse(strings.TrimSpace(in.LinkID))
		if lErr != nil || linkID == uuid.Nil {
			return CampaignLinksOutput{}, fmt.Errorf("%w: invalid link_id %q", mcpdomain.ErrInvalidArgument, in.LinkID)
		}
		hits, hErr := s.reader.ListCampaignLinkHits(ctx, p.ID, websiteID, linkID, 30)
		if hErr != nil {
			return CampaignLinksOutput{}, hErr
		}
		outHits := make([]CampaignLinkHitOutput, 0, len(hits))
		for _, h := range hits {
			outHits = append(outHits, CampaignLinkHitOutput{
				ReferrerDomain: mcpdomain.SanitizeExternalText(h.ReferrerDomain, 160),
				Browser:        mcpdomain.SanitizeExternalText(h.Browser, 48),
				OS:             mcpdomain.SanitizeExternalText(h.OS, 48),
				Device:         mcpdomain.SanitizeExternalText(h.Device, 32),
				CreatedAt:      h.CreatedAt.UTC().Format(time.RFC3339),
			})
		}
		out.SelectedLinkHits = outHits
	}
	return out, nil
}

// ---------- 8. get_event_data ----------

type EventDataInput struct {
	WebsiteID   string                 `json:"website_id" jsonschema:"Target website UUID"`
	Range       string                 `json:"range,omitempty" jsonschema:"Relative period: 24h, today, yesterday, 7d (default), 30d, 90d"`
	StartDate   string                 `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate     string                 `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone    string                 `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override"`
	EventName   string                 `json:"event_name,omitempty" jsonschema:"Optional custom event name to drill into"`
	PropertyKey string                 `json:"property_key,omitempty" jsonschema:"Optional property key to inspect value breakdown"`
	Filters     *mcpdomain.FlatFilters `json:"filters,omitempty" jsonschema:"Optional exact dimension filters"`
	Limit       int                    `json:"limit,omitempty" jsonschema:"Maximum property value rows to return (default 50, max 100)"`
}

type EventPropertyOutput struct {
	EventName    string `json:"event_name"`
	PropertyKey  string `json:"property_key"`
	Total        int64  `json:"total"`
	UniqueValues int64  `json:"unique_values"`
	Visitors     uint64 `json:"visitors"`
}

type EventValueOutput struct {
	EventName     string `json:"event_name"`
	PropertyKey   string `json:"property_key"`
	PropertyValue string `json:"property_value"`
	Total         int64  `json:"total"`
	Visitors      uint64 `json:"visitors"`
}

type EventDataOutput struct {
	WebsiteID           string                   `json:"website_id"`
	Window              mcpdomain.ResolvedWindow `json:"window"`
	TotalCustomEvents   int64                    `json:"total_custom_events"`
	TopEventNames       []RankedMetricOutput     `json:"top_event_names"`
	Properties          []EventPropertyOutput    `json:"properties"`
	Values              []EventValueOutput       `json:"values"`
	UntrustedDataNotice string                   `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetEventData(ctx context.Context, p auth.Principal, in EventDataInput) (EventDataOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return EventDataOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return EventDataOutput{}, err
	}
	tz, _ := s.resolveSiteTimezone(ctx, p.ID, websiteID, in.Timezone)
	win, err := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, tz, s.now())
	if err != nil {
		return EventDataOutput{}, err
	}
	limit := clampInt(in.Limit, defaultListLimit, 1, maxListLimit)
	var filters []mcpdomain.FilterClause
	if in.Filters != nil {
		filters = mcpdomain.BuildFilters(*in.Filters)
	}

	snap, err := s.reader.GetEventData(ctx, p.ID, websiteID, win.Start, win.End, filters, in.EventName, in.PropertyKey, int32(limit))
	if err != nil {
		return EventDataOutput{}, err
	}
	topEvents, _ := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
		PrincipalID: p.ID,
		WebsiteID:   websiteID,
		Dimension:   "event_name",
		Start:       win.Start,
		End:         win.End,
		Filters:     filters,
		Limit:       20,
	})
	topEvents = filterNamedEventRows(topEvents)

	props := make([]EventPropertyOutput, 0, len(snap.Properties))
	for _, prop := range snap.Properties {
		props = append(props, EventPropertyOutput{
			EventName:    mcpdomain.SanitizeExternalText(prop.EventName, 100),
			PropertyKey:  mcpdomain.SanitizeExternalText(prop.PropertyKey, 100),
			Total:        prop.Total,
			UniqueValues: prop.UniqueValues,
			Visitors:     prop.Visitors,
		})
	}
	vals := make([]EventValueOutput, 0, len(snap.Items))
	for _, item := range snap.Items {
		vals = append(vals, EventValueOutput{
			EventName:     mcpdomain.SanitizeExternalText(item.EventName, 100),
			PropertyKey:   mcpdomain.SanitizeExternalText(item.PropertyKey, 100),
			PropertyValue: mcpdomain.SanitizeExternalText(item.PropertyValue, maxBriefTextRunes),
			Total:         item.Total,
			Visitors:      item.Visitors,
		})
	}

	return EventDataOutput{
		WebsiteID:           websiteID.String(),
		Window:              win,
		TotalCustomEvents:   snap.TotalEvents,
		TopEventNames:       formatRankedMetrics(topEvents, snap.TotalEvents, nil),
		Properties:          props,
		Values:              vals,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

// filterNamedEventRows 剔除无事件名页面浏览产生的空值与 (direct) 占位项，确保事件维度与 get_event_data 仅展示具名自定义事件。
func filterNamedEventRows(rows []mcpdomain.MetricRow) []mcpdomain.MetricRow {
	if len(rows) == 0 {
		return nil
	}
	out := make([]mcpdomain.MetricRow, 0, len(rows))
	for _, r := range rows {
		val := strings.TrimSpace(r.Value)
		if val == "" || val == "(direct)" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// normalizeConversionMatchType 将 MCP 客户端常见的 url/url_path 别名归一化为报表引擎规范的 path 类型。
func normalizeConversionMatchType(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	switch t {
	case "url", "url_path":
		return "path"
	default:
		return t
	}
}

// ---------- 9. analyze_conversion ----------

type ConversionStepInput struct {
	Name  string `json:"name,omitempty" jsonschema:"Optional goal display label (used in goals mode)"`
	Type  string `json:"type" jsonschema:"Match type: path (alias: url) or event"`
	Value string `json:"value" jsonschema:"Exact URL path (e.g. /signup) or custom event name"`
}

type AnalyzeConversionInput struct {
	WebsiteID     string                `json:"website_id" jsonschema:"Target website UUID"`
	Mode          string                `json:"mode" jsonschema:"Analysis model: goals, funnel, attribution, retention, or journey"`
	Range         string                `json:"range,omitempty" jsonschema:"Relative period: 24h, 7d, 30d (default), 90d"`
	StartDate     string                `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate       string                `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone      string                `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override"`
	Steps         []ConversionStepInput `json:"steps,omitempty" jsonschema:"Goal definitions (1..20 for goals mode) or ordered funnel steps (2..8 for funnel mode)"`
	WindowMinutes int                   `json:"window_minutes,omitempty" jsonschema:"Conversion window in minutes for funnel mode (default 60)"`
	Model         string                `json:"model,omitempty" jsonschema:"Attribution model: first_touch (default) or last_touch"`
	Channel       string                `json:"channel,omitempty" jsonschema:"Attribution channel: referrer_domain (default) or utm_source"`
	GoalType      string                `json:"goal_type,omitempty" jsonschema:"Attribution goal type: path (alias: url) or event"`
	GoalValue     string                `json:"goal_value,omitempty" jsonschema:"Attribution goal target URL path or event name"`
	LookbackDays  int                   `json:"lookback_days,omitempty" jsonschema:"Attribution lookback days 1..90 (default 30)"`
	MaxDays       int                   `json:"max_days,omitempty" jsonschema:"Retention horizon in days 1..30 (default 14)"`
	JourneySteps  int                   `json:"journey_steps,omitempty" jsonschema:"Journey path depth 2..7 (default 4)"`
	StartPath     string                `json:"start_path,omitempty" jsonschema:"Optional journey starting URL path"`
	EndPath       string                `json:"end_path,omitempty" jsonschema:"Optional journey ending URL path"`
	Limit         int                   `json:"limit,omitempty" jsonschema:"Maximum journey paths 1..50 (default 20)"`
}

type AnalyzeConversionOutput struct {
	CoverageNotice      string                   `json:"coverage_notice,omitempty"`
	WebsiteID           string                   `json:"website_id"`
	Mode                string                   `json:"mode"`
	Window              mcpdomain.ResolvedWindow `json:"window"`
	Result              any                      `json:"result"`
	UntrustedDataNotice string                   `json:"untrusted_data_notice"`
}

func (s *OperationsService) AnalyzeConversion(ctx context.Context, p auth.Principal, in AnalyzeConversionInput) (AnalyzeConversionOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return AnalyzeConversionOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return AnalyzeConversionOutput{}, err
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case "goals", "funnel", "attribution", "retention", "journey":
	default:
		return AnalyzeConversionOutput{}, fmt.Errorf("%w: unsupported mode %q (allowed: goals, funnel, attribution, retention, journey)", mcpdomain.ErrInvalidArgument, in.Mode)
	}
	rangeStr := strings.TrimSpace(in.Range)
	if rangeStr == "" && strings.TrimSpace(in.StartDate) == "" {
		rangeStr = "30d"
	}
	if strings.EqualFold(rangeStr, "all") {
		return AnalyzeConversionOutput{}, fmt.Errorf("%w: analyze_conversion requires a bounded time range (max 366 days)", mcpdomain.ErrInvalidArgument)
	}
	tz, _ := s.resolveSiteTimezone(ctx, p.ID, websiteID, in.Timezone)
	win, err := mcpdomain.ResolveTimeRange(rangeStr, in.StartDate, in.EndDate, tz, s.now())
	if err != nil {
		return AnalyzeConversionOutput{}, err
	}

	steps := make([]mcpdomain.ConversionStep, 0, len(in.Steps))
	for _, st := range in.Steps {
		steps = append(steps, mcpdomain.ConversionStep{
			Name:  strings.TrimSpace(st.Name),
			Type:  normalizeConversionMatchType(st.Type),
			Value: strings.TrimSpace(st.Value),
		})
	}

	res, err := s.reader.RunConversion(ctx, mcpdomain.ConversionQueryParams{
		PrincipalID:    p.ID,
		WebsiteID:      websiteID,
		Mode:           mode,
		ViewerTimezone: win.Timezone,
		Start:          win.Start,
		End:            win.End,
		Steps:          steps,
		WindowMinutes:  in.WindowMinutes,
		Model:          strings.ToLower(strings.TrimSpace(in.Model)),
		Channel:        strings.ToLower(strings.TrimSpace(in.Channel)),
		GoalType:       normalizeConversionMatchType(in.GoalType),
		GoalValue:      strings.TrimSpace(in.GoalValue),
		LookbackDays:   in.LookbackDays,
		MaxDays:        clampInt(in.MaxDays, 14, 1, 30),
		JourneySteps:   clampInt(in.JourneySteps, 4, 2, 7),
		StartPath:      strings.TrimSpace(in.StartPath),
		EndPath:        strings.TrimSpace(in.EndPath),
		Limit:          clampInt(in.Limit, 20, 1, 50),
	})
	if err != nil {
		return AnalyzeConversionOutput{}, err
	}

	var decoded any
	if len(res.Payload) > 0 {
		if uErr := json.Unmarshal(res.Payload, &decoded); uErr != nil {
			return AnalyzeConversionOutput{}, fmt.Errorf("decode conversion payload: %w", uErr)
		}
		decoded = sanitizeJSONValue(decoded)
	}

	var notice string
	if report, ok := decoded.(map[string]any); ok {
		switch {
		case report["coverage"] == "history_gap":
			notice = "Historical data is incomplete. Results are unavailable. Do not interpret empty arrays or counters as zero activity."
		case report["lookback_coverage"] == "history_gap":
			notice = "The conversion window is complete but historical touchpoints are missing. Keep unknown sources separate from direct visits."
		}
	}
	return AnalyzeConversionOutput{
		CoverageNotice:      notice,
		WebsiteID:           websiteID.String(),
		Mode:                res.Mode,
		Window:              win,
		Result:              decoded,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

func sanitizeJSONValue(v any) any {
	switch val := v.(type) {
	case string:
		return mcpdomain.SanitizeExternalText(val, maxBriefTextRunes)
	case []any:
		for i := range val {
			val[i] = sanitizeJSONValue(val[i])
		}
		return val
	case map[string]any:
		for k, item := range val {
			val[k] = sanitizeJSONValue(item)
		}
		return val
	default:
		return v
	}
}

// ---------- 10. get_experience_health ----------
