package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	mcpdomain "umami-go/internal/platform/mcp/domain"
	"umami-go/shared/infrastructure/http/auth"
)

const (
	defaultListLimit        = 50
	maxListLimit            = 100
	maxCompareWebsites      = 20
	maxCompareConcurrency   = 4
	maxBreakdownLimit       = 100
	defaultBreakdownLimit   = 20
	maxRealtimeLimit        = 50
	defaultRealtimeLimit    = 20
	maxErrorIssuesLimit     = 50
	defaultErrorIssuesLimit = 20
	maxBriefTextRunes       = 240
	maxStackRunes           = 400
)

// OperationsService 面向 AI Agent 运营分析场景封装 10 个只读 MCP 查询工具。
// 所有方法均校验 API Key 作用域、通过跨座窄口执行只读查询并由服务端预计算派生指标。
type OperationsService struct {
	reader mcpdomain.AnalyticsReader
	nowFn  func() time.Time
}

func NewOperationsService(reader mcpdomain.AnalyticsReader) *OperationsService {
	return &OperationsService{
		reader: reader,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

func (s *OperationsService) WithClock(fn func() time.Time) *OperationsService {
	if fn != nil {
		s.nowFn = fn
	}
	return s
}

func (s *OperationsService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return time.Now().UTC()
}

func requireScopes(p auth.Principal, scopes ...string) error {
	for _, sc := range scopes {
		if p.HasScope(sc) {
			continue
		}
		if (sc == "analytics:read" || sc == "websites:read") && p.CanAdminAnalyticsInspect() {
			continue
		}
		return fmt.Errorf("%w: missing required scope %q", mcpdomain.ErrInsufficientScope, sc)
	}
	return nil
}

func requireAnyScope(p auth.Principal, scopes ...string) error {
	for _, sc := range scopes {
		if p.HasScope(sc) {
			return nil
		}
		if (sc == "analytics:read" || sc == "websites:read") && p.CanAdminAnalyticsInspect() {
			return nil
		}
	}
	return fmt.Errorf("%w: requires one of scopes %v", mcpdomain.ErrInsufficientScope, scopes)
}

func resolveScopeMode(p auth.Principal) string {
	if len(p.AllowedWebsiteIDs) > 0 {
		if p.CanAdminAnalyticsInspect() {
			return "platform_whitelist"
		}
		return "website_whitelist"
	}
	if p.CanAdminAnalyticsInspect() {
		return "platform_all"
	}
	return "user_and_teams"
}

func parseWebsiteUUID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: invalid website_id %q", mcpdomain.ErrInvalidArgument, raw)
	}
	return id, nil
}

func parseAuthorizedWebsiteUUID(p auth.Principal, raw string) (uuid.UUID, error) {
	id, err := parseWebsiteUUID(raw)
	if err != nil {
		return uuid.Nil, err
	}
	if !p.AllowsWebsite(id) {
		return uuid.Nil, mcpdomain.ErrWebsiteForbidden
	}
	return id, nil
}

func (s *OperationsService) resolveSiteTimezone(ctx context.Context, principalID, websiteID uuid.UUID, requestedTZ string) (string, *mcpdomain.WebsiteInfo) {
	tz := strings.TrimSpace(requestedTZ)
	sites, err := s.reader.ListVisibleWebsites(ctx, principalID, 200, 0)
	if err == nil {
		for i := range sites {
			if sites[i].ID == websiteID {
				info := sites[i]
				if tz == "" && strings.TrimSpace(info.ReportTimezone) != "" {
					tz = info.ReportTimezone
				}
				if tz == "" {
					tz = "UTC"
				}
				return tz, &info
			}
		}
	}
	if tz == "" {
		tz = "UTC"
	}
	return tz, nil
}

func clampInt(v, def, minVal, maxVal int) int {
	if v <= 0 {
		return def
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// ---------- 1. list_websites ----------

type ListWebsitesInput struct {
	Keyword string `json:"keyword,omitempty" jsonschema:"Optional case-insensitive filter matching website name or domain"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum websites to return (default 50, max 100)"`
}

type WebsiteSummaryOutput struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Domain         string `json:"domain"`
	ReportTimezone string `json:"report_timezone"`
	ShareID        string `json:"share_id,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type ListWebsitesOutput struct {
	ScopeMode           string                 `json:"scope_mode"`
	Total               int                    `json:"total"`
	Websites            []WebsiteSummaryOutput `json:"websites"`
	UntrustedDataNotice string                 `json:"untrusted_data_notice"`
}

func (s *OperationsService) ListWebsites(ctx context.Context, p auth.Principal, in ListWebsitesInput) (ListWebsitesOutput, error) {
	if err := requireAnyScope(p, "websites:read", "analytics:read"); err != nil {
		return ListWebsitesOutput{}, err
	}
	limit := clampInt(in.Limit, defaultListLimit, 1, maxListLimit)
	raw, err := s.reader.ListVisibleWebsites(ctx, p.ID, 200, 0)
	if err != nil {
		return ListWebsitesOutput{}, err
	}
	includeConfigMeta := p.HasScope("websites:read") || p.CanAdminAnalyticsInspect()
	kw := strings.ToLower(strings.TrimSpace(in.Keyword))
	items := make([]WebsiteSummaryOutput, 0, min(len(raw), limit))
	for _, w := range raw {
		if !p.AllowsWebsite(w.ID) {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(w.Name), kw) && !strings.Contains(strings.ToLower(w.Domain), kw) {
			continue
		}
		shareID := ""
		if includeConfigMeta {
			shareID = w.ShareID
		}
		items = append(items, WebsiteSummaryOutput{
			ID:             w.ID.String(),
			Name:           mcpdomain.SanitizeExternalText(w.Name, 120),
			Domain:         mcpdomain.SanitizeExternalText(w.Domain, 160),
			ReportTimezone: w.ReportTimezone,
			ShareID:        shareID,
			CreatedAt:      w.CreatedAt.UTC().Format(time.RFC3339),
		})
		if len(items) >= limit {
			break
		}
	}
	return ListWebsitesOutput{
		ScopeMode:           resolveScopeMode(p),
		Total:               len(items),
		Websites:            items,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

// ---------- 2. compare_websites_summary ----------

type CompareWebsitesInput struct {
	WebsiteIDs []string `json:"website_ids,omitempty" jsonschema:"Optional list of website UUIDs to compare; defaults to all accessible websites (max 20)"`
	Range      string   `json:"range,omitempty" jsonschema:"Relative period: 24h, today, yesterday, 7d (default), 30d, 90d"`
	StartDate  string   `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate    string   `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone   string   `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override; defaults to each website report_timezone"`
	SortBy     string   `json:"sort_by,omitempty" jsonschema:"Ranking metric: visitors (default), pageviews, visits, growth_pct"`
	Limit      int      `json:"limit,omitempty" jsonschema:"Maximum websites to compare (default 20, max 20)"`
}

type WebsiteComparisonItem struct {
	WebsiteID      string                   `json:"website_id"`
	Name           string                   `json:"name"`
	Domain         string                   `json:"domain"`
	Timezone       string                   `json:"timezone"`
	Current        mcpdomain.ComputedKPIs   `json:"current"`
	Comparison     *mcpdomain.KPIComparison `json:"comparison,omitempty"`
	DetailCoverage string                   `json:"detail_coverage,omitempty"`
}

type PortfolioTotals struct {
	WebsitesCompared  int    `json:"websites_compared"`
	TotalPageviews    int64  `json:"total_pageviews"`
	TotalVisits       int64  `json:"total_visits"`
	TotalEvents       int64  `json:"total_events"`
	SumSiteVisitors   uint64 `json:"sum_website_visitors"`
	SumVisitorsNotice string `json:"sum_visitors_notice"`
}

type CompareWebsitesOutput struct {
	Range               string                  `json:"range"`
	SortBy              string                  `json:"sort_by"`
	Portfolio           PortfolioTotals         `json:"portfolio"`
	Websites            []WebsiteComparisonItem `json:"websites"`
	UntrustedDataNotice string                  `json:"untrusted_data_notice"`
}

func (s *OperationsService) CompareWebsitesSummary(ctx context.Context, p auth.Principal, in CompareWebsitesInput) (CompareWebsitesOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return CompareWebsitesOutput{}, err
	}
	if strings.EqualFold(strings.TrimSpace(in.Range), "all") {
		return CompareWebsitesOutput{}, fmt.Errorf("%w: compare_websites_summary requires a bounded period (24h, today, yesterday, 7d, 30d, 90d or start_date/end_date)", mcpdomain.ErrInvalidArgument)
	}
	sortBy := strings.ToLower(strings.TrimSpace(in.SortBy))
	if sortBy == "" {
		sortBy = "visitors"
	}
	switch sortBy {
	case "visitors", "pageviews", "visits", "growth_pct":
	default:
		return CompareWebsitesOutput{}, fmt.Errorf("%w: unsupported sort_by %q (allowed: visitors, pageviews, visits, growth_pct)", mcpdomain.ErrInvalidArgument, in.SortBy)
	}
	limit := clampInt(in.Limit, maxCompareWebsites, 1, maxCompareWebsites)

	visible, err := s.reader.ListVisibleWebsites(ctx, p.ID, 200, 0)
	if err != nil {
		return CompareWebsitesOutput{}, err
	}
	visibleMap := make(map[uuid.UUID]mcpdomain.WebsiteInfo, len(visible))
	allowedVisible := make([]mcpdomain.WebsiteInfo, 0, len(visible))
	for _, w := range visible {
		if !p.AllowsWebsite(w.ID) {
			continue
		}
		visibleMap[w.ID] = w
		allowedVisible = append(allowedVisible, w)
	}

	var targets []mcpdomain.WebsiteInfo
	if len(in.WebsiteIDs) > 0 {
		seen := make(map[uuid.UUID]struct{}, len(in.WebsiteIDs))
		for _, rawID := range in.WebsiteIDs {
			id, pErr := parseAuthorizedWebsiteUUID(p, rawID)
			if pErr != nil {
				return CompareWebsitesOutput{}, pErr
			}
			if _, dup := seen[id]; dup {
				continue
			}
			site, ok := visibleMap[id]
			if !ok {
				return CompareWebsitesOutput{}, fmt.Errorf("%w: website %s", mcpdomain.ErrWebsiteForbidden, id)
			}
			seen[id] = struct{}{}
			targets = append(targets, site)
			if len(targets) >= limit {
				break
			}
		}
	} else {
		for _, w := range allowedVisible {
			targets = append(targets, w)
			if len(targets) >= limit {
				break
			}
		}
	}

	now := s.now()
	// 预先校验日期与时区，避免对每个站点重复返回同一入参错误。
	sampleTZ := strings.TrimSpace(in.Timezone)
	if sampleTZ == "" {
		sampleTZ = "UTC"
	}
	sampleWindow, err := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, sampleTZ, now)
	if err != nil {
		return CompareWebsitesOutput{}, err
	}

	results := make([]WebsiteComparisonItem, len(targets))
	errs := make([]error, len(targets))
	sem := make(chan struct{}, maxCompareConcurrency)
	var wg sync.WaitGroup
	for idx, site := range targets {
		wg.Add(1)
		go func(i int, target mcpdomain.WebsiteInfo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			tz := strings.TrimSpace(in.Timezone)
			if tz == "" {
				tz = target.ReportTimezone
			}
			if tz == "" {
				tz = "UTC"
			}
			win, wErr := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, tz, now)
			if wErr != nil {
				errs[i] = wErr
				return
			}
			currSnap, cErr := s.reader.GetOverview(ctx, mcpdomain.OverviewQueryParams{
				PrincipalID:       p.ID,
				WebsiteID:         target.ID,
				ViewerTimezone:    win.Timezone,
				Start:             win.Start,
				End:               win.End,
				IncludeVisitStats: true,
			})
			if cErr != nil {
				errs[i] = cErr
				return
			}
			currKPI := mcpdomain.ComputeKPIs(
				currSnap.Stats.Pageviews,
				currSnap.Stats.Visitors,
				currSnap.Stats.Visits,
				currSnap.Stats.Events,
				currSnap.Stats.Bounces,
				currSnap.Stats.TotalDurationSec,
			)
			var cmp *mcpdomain.KPIComparison
			if win.HasPrevious {
				prevSnap, pErr := s.reader.GetOverview(ctx, mcpdomain.OverviewQueryParams{
					PrincipalID:       p.ID,
					WebsiteID:         target.ID,
					ViewerTimezone:    win.Timezone,
					Start:             win.PrevStart,
					End:               win.PrevEnd,
					IncludeVisitStats: true,
				})
				if pErr == nil {
					prevKPI := mcpdomain.ComputeKPIs(
						prevSnap.Stats.Pageviews,
						prevSnap.Stats.Visitors,
						prevSnap.Stats.Visits,
						prevSnap.Stats.Events,
						prevSnap.Stats.Bounces,
						prevSnap.Stats.TotalDurationSec,
					)
					c := mcpdomain.CompareKPIs(currKPI, prevKPI)
					cmp = &c
				}
			}
			results[i] = WebsiteComparisonItem{
				WebsiteID:      target.ID.String(),
				Name:           mcpdomain.SanitizeExternalText(target.Name, 120),
				Domain:         mcpdomain.SanitizeExternalText(target.Domain, 160),
				Timezone:       win.Timezone,
				Current:        currKPI,
				Comparison:     cmp,
				DetailCoverage: currSnap.Stats.DetailCoverage,
			}
		}(idx, site)
	}
	wg.Wait()

	for _, e := range errs {
		if e != nil {
			return CompareWebsitesOutput{}, e
		}
	}

	sort.Slice(results, func(i, j int) bool {
		switch sortBy {
		case "pageviews":
			return results[i].Current.Pageviews > results[j].Current.Pageviews
		case "visits":
			return results[i].Current.Visits > results[j].Current.Visits
		case "growth_pct":
			gi := growthScore(results[i].Comparison)
			gj := growthScore(results[j].Comparison)
			if gi != gj {
				return gi > gj
			}
			return results[i].Current.Visitors > results[j].Current.Visitors
		default:
			if results[i].Current.Visitors != results[j].Current.Visitors {
				return results[i].Current.Visitors > results[j].Current.Visitors
			}
			return results[i].Current.Pageviews > results[j].Current.Pageviews
		}
	})

	portfolio := PortfolioTotals{
		WebsitesCompared:  len(results),
		SumVisitorsNotice: "sum_website_visitors is the sum of per-website unique visitors and is not deduplicated across websites.",
	}
	for _, r := range results {
		portfolio.TotalPageviews += r.Current.Pageviews
		portfolio.TotalVisits += r.Current.Visits
		portfolio.TotalEvents += r.Current.Events
		portfolio.SumSiteVisitors += r.Current.Visitors
	}

	return CompareWebsitesOutput{
		Range:               sampleWindow.RangeLabel,
		SortBy:              sortBy,
		Portfolio:           portfolio,
		Websites:            results,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

func growthScore(cmp *mcpdomain.KPIComparison) float64 {
	if cmp == nil || cmp.Visitors.DeltaPct == nil {
		return -1e9
	}
	return *cmp.Visitors.DeltaPct
}

// ---------- 3. get_operations_brief ----------

type OperationsBriefInput struct {
	WebsiteID string                 `json:"website_id" jsonschema:"Target website UUID (obtain via list_websites)"`
	Range     string                 `json:"range,omitempty" jsonschema:"Relative period: 24h, today, yesterday, 7d (default), 30d, 90d, all"`
	StartDate string                 `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate   string                 `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone  string                 `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override; defaults to website report_timezone"`
	Filters   *mcpdomain.FlatFilters `json:"filters,omitempty" jsonschema:"Optional exact dimension filters"`
}

type RankedMetricOutput struct {
	Value        string   `json:"value"`
	Pageviews    int64    `json:"pageviews"`
	Visitors     uint64   `json:"visitors"`
	SharePct     float64  `json:"share_pct"`
	Country      string   `json:"country,omitempty"`
	Region       string   `json:"region,omitempty"`
	PrevVisitors *uint64  `json:"prev_visitors,omitempty"`
	PrevPVs      *int64   `json:"prev_pageviews,omitempty"`
	PVDeltaPct   *float64 `json:"pv_delta_pct,omitempty"`
	UVDeltaPct   *float64 `json:"uv_delta_pct,omitempty"`
}

type BriefAnnotationOutput struct {
	EventDate string `json:"event_date"`
	Title     string `json:"title"`
	Note      string `json:"note,omitempty"`
}

type BriefErrorSummaryOutput struct {
	Name             string `json:"name"`
	Message          string `json:"message"`
	Occurrences      int64  `json:"occurrences"`
	AffectedSessions int64  `json:"affected_sessions"`
	LastURLPath      string `json:"last_url_path,omitempty"`
	LastSeenAt       string `json:"last_seen_at"`
}

type BriefVitalSummaryOutput struct {
	MetricName string  `json:"metric_name"`
	Samples    int64   `json:"samples"`
	P75        float64 `json:"p75"`
	GoodRate   float64 `json:"good_rate"`
	P75Rating  string  `json:"p75_rating"`
}

type BriefExperienceSnapshot struct {
	OpenIssueCount        int                       `json:"open_issue_count"`
	OpenErrorOccurrences  int64                     `json:"open_error_occurrences"`
	TopOpenErrors         []BriefErrorSummaryOutput `json:"top_open_errors"`
	VitalsTotalSamples    int64                     `json:"vitals_total_samples"`
	CoreWebVitalsRatings  []BriefVitalSummaryOutput `json:"core_web_vitals_ratings"`
}

type DataCoverageOutput struct {
	DetailCoverage       string `json:"detail_coverage"`
	SummarySince         string `json:"summary_since,omitempty"`
	DetailAvailableSince string `json:"detail_available_since,omitempty"`
	ArchivedBefore       string `json:"archived_before,omitempty"`
	TimezoneFallback     bool   `json:"timezone_fallback,omitempty"`
}

type OperationsBriefOutput struct {
	WebsiteID           string                      `json:"website_id"`
	WebsiteName         string                      `json:"website_name,omitempty"`
	WebsiteDomain       string                      `json:"website_domain,omitempty"`
	Window              mcpdomain.ResolvedWindow    `json:"window"`
	DataCoverage        DataCoverageOutput          `json:"data_coverage"`
	ActiveVisitors30m   uint64                      `json:"active_visitors_30m"`
	CurrentKPIs         mcpdomain.ComputedKPIs      `json:"current_kpis"`
	Comparison          *mcpdomain.KPIComparison    `json:"comparison,omitempty"`
	Granularity         string                      `json:"granularity,omitempty"`
	Series              []mcpdomain.TimeSeriesPoint `json:"series"`
	AnomalyDays         []mcpdomain.AnomalyDay      `json:"anomaly_days"`
	TopPages            []RankedMetricOutput        `json:"top_pages"`
	TopReferrers        []RankedMetricOutput        `json:"top_referrers"`
	TopUTMSources       []RankedMetricOutput        `json:"top_utm_sources"`
	TopCountries        []RankedMetricOutput        `json:"top_countries"`
	TopRegions          []RankedMetricOutput        `json:"top_regions"`
	TopDevices          []RankedMetricOutput        `json:"top_devices"`
	Annotations         []BriefAnnotationOutput     `json:"annotations"`
	Experience          BriefExperienceSnapshot     `json:"experience"`
	UntrustedDataNotice string                      `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetOperationsBrief(ctx context.Context, p auth.Principal, in OperationsBriefInput) (OperationsBriefOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return OperationsBriefOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return OperationsBriefOutput{}, err
	}
	tz, siteInfo := s.resolveSiteTimezone(ctx, p.ID, websiteID, in.Timezone)
	now := s.now()
	win, err := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, tz, now)
	if err != nil {
		return OperationsBriefOutput{}, err
	}
	var filters []mcpdomain.FilterClause
	if in.Filters != nil {
		filters = mcpdomain.BuildFilters(*in.Filters)
	}

	// 先查主概览，既获取核心指标又完成权威多租户归属核验。
	currSnap, err := s.reader.GetOverview(ctx, mcpdomain.OverviewQueryParams{
		PrincipalID:       p.ID,
		WebsiteID:         websiteID,
		ViewerTimezone:    win.Timezone,
		Start:             win.Start,
		End:               win.End,
		AllTime:           win.AllTime,
		Filters:           filters,
		IncludeVisitStats: true,
	})
	if err != nil {
		return OperationsBriefOutput{}, err
	}

	currKPI := mcpdomain.ComputeKPIs(
		currSnap.Stats.Pageviews,
		currSnap.Stats.Visitors,
		currSnap.Stats.Visits,
		currSnap.Stats.Events,
		currSnap.Stats.Bounces,
		currSnap.Stats.TotalDurationSec,
	)

	var (
		prevKPI      *mcpdomain.ComputedKPIs
		activeCount  uint64
		topPages     []mcpdomain.MetricRow
		topReferrers []mcpdomain.MetricRow
		topUTM       []mcpdomain.MetricRow
		topCountries []mcpdomain.MetricRow
		topRegions   []mcpdomain.MetricRow
		topDevices   []mcpdomain.MetricRow
		annotations  []mcpdomain.AnnotationItem
		errorIssues  []mcpdomain.ErrorIssueSnapshot
		vitalsSnap   mcpdomain.VitalsSnapshot
	)

	// 附属运营维度与体验快照受控并发读取，单个非关键辅助查询失败不阻断核心简报。
	sem := make(chan struct{}, maxCompareConcurrency)
	var wg sync.WaitGroup
	runTask := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			fn()
		}()
	}

	if win.HasPrevious {
		runTask(func() {
			prevSnap, pErr := s.reader.GetOverview(ctx, mcpdomain.OverviewQueryParams{
				PrincipalID:       p.ID,
				WebsiteID:         websiteID,
				ViewerTimezone:    win.Timezone,
				Start:             win.PrevStart,
				End:               win.PrevEnd,
				Filters:           filters,
				IncludeVisitStats: true,
			})
			if pErr == nil {
				k := mcpdomain.ComputeKPIs(
					prevSnap.Stats.Pageviews,
					prevSnap.Stats.Visitors,
					prevSnap.Stats.Visits,
					prevSnap.Stats.Events,
					prevSnap.Stats.Bounces,
					prevSnap.Stats.TotalDurationSec,
				)
				prevKPI = &k
			}
		})
	}
	runTask(func() {
		if cnt, _, aErr := s.reader.GetActiveVisitors(ctx, p.ID, websiteID, now); aErr == nil {
			activeCount = cnt
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "url_path",
			Start: win.Start, End: win.End, Filters: filters, Limit: 10,
		}); mErr == nil {
			topPages = rows
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "referrer_domain",
			Start: win.Start, End: win.End, Filters: filters, Limit: 10,
		}); mErr == nil {
			topReferrers = rows
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "utm_source",
			Start: win.Start, End: win.End, Filters: filters, Limit: 10,
		}); mErr == nil {
			topUTM = rows
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "country",
			Start: win.Start, End: win.End, Filters: filters, Limit: 5,
		}); mErr == nil {
			topCountries = rows
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "region",
			Start: win.Start, End: win.End, Filters: filters, Limit: 5,
		}); mErr == nil {
			topRegions = rows
		}
	})
	runTask(func() {
		if rows, mErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "device",
			Start: win.Start, End: win.End, Filters: filters, Limit: 5,
		}); mErr == nil {
			topDevices = rows
		}
	})
	runTask(func() {
		if rows, aErr := s.reader.ListAnnotations(ctx, p.ID, websiteID, win.Start, win.End); aErr == nil {
			annotations = rows
		}
	})
	runTask(func() {
		if rows, eErr := s.reader.ListErrorIssues(ctx, p.ID, websiteID, "open", win.Start, win.End, 20); eErr == nil {
			errorIssues = rows
		}
	})
	runTask(func() {
		if snap, vErr := s.reader.GetVitals(ctx, p.ID, websiteID, "", win.Start, win.End); vErr == nil {
			vitalsSnap = snap
		}
	})
	wg.Wait()

	var cmp *mcpdomain.KPIComparison
	if prevKPI != nil {
		c := mcpdomain.CompareKPIs(currKPI, *prevKPI)
		cmp = &c
	}

	outAnns := make([]BriefAnnotationOutput, 0, min(len(annotations), 20))
	for i, a := range annotations {
		if i >= 20 {
			break
		}
		outAnns = append(outAnns, BriefAnnotationOutput{
			EventDate: a.EventDate,
			Title:     mcpdomain.SanitizeExternalText(a.Title, 120),
			Note:      mcpdomain.SanitizeExternalText(a.Note, maxBriefTextRunes),
		})
	}

	expSnap := BriefExperienceSnapshot{
		OpenIssueCount:       len(errorIssues),
		TopOpenErrors:        make([]BriefErrorSummaryOutput, 0, min(len(errorIssues), 5)),
		VitalsTotalSamples:   vitalsSnap.TotalSamples,
		CoreWebVitalsRatings: make([]BriefVitalSummaryOutput, 0, len(vitalsSnap.Metrics)),
	}
	for i, iss := range errorIssues {
		expSnap.OpenErrorOccurrences += iss.Occurrences
		if i < 5 {
			expSnap.TopOpenErrors = append(expSnap.TopOpenErrors, BriefErrorSummaryOutput{
				Name:             mcpdomain.SanitizeExternalText(iss.Name, 80),
				Message:          mcpdomain.SanitizeExternalText(iss.Message, 180),
				Occurrences:      iss.Occurrences,
				AffectedSessions: iss.AffectedSessions,
				LastURLPath:      mcpdomain.SanitizeExternalText(iss.LastURLPath, 160),
				LastSeenAt:       iss.LastSeenAt.UTC().Format(time.RFC3339),
			})
		}
	}
	for _, m := range vitalsSnap.Metrics {
		expSnap.CoreWebVitalsRatings = append(expSnap.CoreWebVitalsRatings, BriefVitalSummaryOutput{
			MetricName: m.MetricName,
			Samples:    m.Samples,
			P75:        mcpdomain.Round2(m.P75),
			GoodRate:   mcpdomain.Round2(m.GoodRate),
			P75Rating:  m.P75Rating,
		})
	}

	cov := DataCoverageOutput{
		DetailCoverage:   currSnap.Stats.DetailCoverage,
		SummarySince:     currSnap.Stats.SummarySince,
		ArchivedBefore:   currSnap.Stats.ArchivedBefore,
		TimezoneFallback: currSnap.Stats.TimezoneFallback,
	}
	if cov.DetailCoverage == "" {
		cov.DetailCoverage = "full"
	}
	if currSnap.Stats.DetailAvailableSince != nil {
		cov.DetailAvailableSince = currSnap.Stats.DetailAvailableSince.UTC().Format(time.RFC3339)
	}

	anomalies := mcpdomain.DetectAnomalyDays(currSnap.Series)
	if anomalies == nil {
		anomalies = []mcpdomain.AnomalyDay{}
	}
	series := currSnap.Series
	if series == nil {
		series = []mcpdomain.TimeSeriesPoint{}
	}

	out := OperationsBriefOutput{
		WebsiteID:           websiteID.String(),
		Window:              win,
		DataCoverage:        cov,
		ActiveVisitors30m:   activeCount,
		CurrentKPIs:         currKPI,
		Comparison:          cmp,
		Granularity:         currSnap.Granularity,
		Series:              series,
		AnomalyDays:         anomalies,
		TopPages:            formatRankedMetrics(topPages, currSnap.Stats.Pageviews, nil),
		TopReferrers:        formatRankedMetrics(topReferrers, currSnap.Stats.Pageviews, nil),
		TopUTMSources:       formatRankedMetrics(topUTM, currSnap.Stats.Pageviews, nil),
		TopCountries:        formatRankedMetrics(topCountries, currSnap.Stats.Pageviews, nil),
		TopRegions:          formatRankedMetrics(topRegions, currSnap.Stats.Pageviews, nil),
		TopDevices:          formatRankedMetrics(topDevices, currSnap.Stats.Pageviews, nil),
		Annotations:         outAnns,
		Experience:          expSnap,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}
	if siteInfo != nil {
		out.WebsiteName = mcpdomain.SanitizeExternalText(siteInfo.Name, 120)
		out.WebsiteDomain = mcpdomain.SanitizeExternalText(siteInfo.Domain, 160)
	}
	return out, nil
}

func formatRankedMetrics(rows []mcpdomain.MetricRow, totalPV int64, prevMap map[string]mcpdomain.MetricRow) []RankedMetricOutput {
	if len(rows) == 0 {
		return []RankedMetricOutput{}
	}
	denom := totalPV
	if denom <= 0 {
		for _, r := range rows {
			denom += r.Pageviews
		}
	}
	out := make([]RankedMetricOutput, 0, len(rows))
	for _, r := range rows {
		share := 0.0
		if denom > 0 {
			share = mcpdomain.Round2(float64(r.Pageviews) * 100 / float64(denom))
		}
		item := RankedMetricOutput{
			Value:     mcpdomain.SanitizeExternalText(r.Value, maxBriefTextRunes),
			Pageviews: r.Pageviews,
			Visitors:  r.Visitors,
			SharePct:  share,
			Country:   mcpdomain.SanitizeExternalText(r.Country, 32),
			Region:    mcpdomain.SanitizeExternalText(r.Region, 64),
		}
		if prevMap != nil {
			prev := prevMap[r.Value]
			pv := prev.Pageviews
			uv := prev.Visitors
			item.PrevPVs = &pv
			item.PrevVisitors = &uv
			if prev.Pageviews > 0 {
				d := mcpdomain.Round2(float64(r.Pageviews-prev.Pageviews) * 100 / float64(prev.Pageviews))
				item.PVDeltaPct = &d
			}
			if prev.Visitors > 0 {
				d := mcpdomain.Round2(float64(int64(r.Visitors)-int64(prev.Visitors)) * 100 / float64(prev.Visitors))
				item.UVDeltaPct = &d
			}
		}
		out = append(out, item)
	}
	return out
}

// ---------- 4. get_dimension_breakdown ----------

type DimensionBreakdownInput struct {
	WebsiteID string                 `json:"website_id" jsonschema:"Target website UUID"`
	Dimension string                 `json:"dimension" jsonschema:"Dimension to rank: url_path (or url), referrer_domain (or referrer), country, region, city, device, browser, os, utm_source, event_name (or event)"`
	Range     string                 `json:"range,omitempty" jsonschema:"Relative period: 24h, today, yesterday, 7d (default), 30d, 90d, all"`
	StartDate string                 `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate   string                 `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone  string                 `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override"`
	Filters   *mcpdomain.FlatFilters `json:"filters,omitempty" jsonschema:"Optional exact dimension filters"`
	Compare   *bool                  `json:"compare,omitempty" jsonschema:"Compare each item against previous period (defaults to true for bounded ranges)"`
	Limit     int                    `json:"limit,omitempty" jsonschema:"Maximum items to return (default 20, max 100)"`
}

type DimensionBreakdownOutput struct {
	WebsiteID           string                   `json:"website_id"`
	Dimension           string                   `json:"dimension"`
	Window              mcpdomain.ResolvedWindow `json:"window"`
	PeriodTotalPVs      int64                    `json:"period_total_pageviews"`
	Items               []RankedMetricOutput     `json:"items"`
	UntrustedDataNotice string                   `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetDimensionBreakdown(ctx context.Context, p auth.Principal, in DimensionBreakdownInput) (DimensionBreakdownOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return DimensionBreakdownOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return DimensionBreakdownOutput{}, err
	}
	dim, err := mcpdomain.NormalizeDimension(in.Dimension)
	if err != nil {
		return DimensionBreakdownOutput{}, err
	}
	tz, _ := s.resolveSiteTimezone(ctx, p.ID, websiteID, in.Timezone)
	win, err := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, tz, s.now())
	if err != nil {
		return DimensionBreakdownOutput{}, err
	}
	limit := clampInt(in.Limit, defaultBreakdownLimit, 1, maxBreakdownLimit)
	var filters []mcpdomain.FilterClause
	if in.Filters != nil {
		filters = mcpdomain.BuildFilters(*in.Filters)
	}

	rows, err := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
		PrincipalID: p.ID,
		WebsiteID:   websiteID,
		Dimension:   dim,
		Start:       win.Start,
		End:         win.End,
		Filters:     filters,
		Limit:       int32(limit),
	})
	if err != nil {
		return DimensionBreakdownOutput{}, err
	}
	if dim == "event_name" {
		rows = filterNamedEventRows(rows)
	}

	var totalPV int64
	if ov, ovErr := s.reader.GetOverview(ctx, mcpdomain.OverviewQueryParams{
		PrincipalID:    p.ID,
		WebsiteID:      websiteID,
		ViewerTimezone: win.Timezone,
		Start:          win.Start,
		End:            win.End,
		AllTime:        win.AllTime,
		Filters:        filters,
	}); ovErr == nil {
		if dim == "event_name" {
			totalPV = ov.Stats.Events
		} else {
			totalPV = ov.Stats.Pageviews
		}
	}

	wantCompare := win.HasPrevious
	if in.Compare != nil {
		wantCompare = *in.Compare && win.HasPrevious
	}
	var prevMap map[string]mcpdomain.MetricRow
	if wantCompare {
		if prevRows, pErr := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
			PrincipalID: p.ID,
			WebsiteID:   websiteID,
			Dimension:   dim,
			Start:       win.PrevStart,
			End:         win.PrevEnd,
			Filters:     filters,
			Limit:       200,
		}); pErr == nil {
			if dim == "event_name" {
				prevRows = filterNamedEventRows(prevRows)
			}
			prevMap = make(map[string]mcpdomain.MetricRow, len(prevRows))
			for _, pr := range prevRows {
				prevMap[pr.Value] = pr
			}
		}
	}

	return DimensionBreakdownOutput{
		WebsiteID:           websiteID.String(),
		Dimension:           dim,
		Window:              win,
		PeriodTotalPVs:      totalPV,
		Items:               formatRankedMetrics(rows, totalPV, prevMap),
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

// ---------- 5. get_realtime_traffic ----------

type RealtimeTrafficInput struct {
	WebsiteID     string `json:"website_id" jsonschema:"Target website UUID"`
	WindowMinutes int    `json:"window_minutes,omitempty" jsonschema:"Recent stream window in minutes (default 30, range 5..60)"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum recent events to return (default 20, max 50)"`
}

type RealtimeEventOutput struct {
	EventType      string `json:"event_type"`
	URLPath        string `json:"url_path"`
	ReferrerDomain string `json:"referrer_domain,omitempty"`
	EventName      string `json:"event_name,omitempty"`
	UTMSource      string `json:"utm_source,omitempty"`
	Country        string `json:"country,omitempty"`
	Region         string `json:"region,omitempty"`
	City           string `json:"city,omitempty"`
	Device         string `json:"device,omitempty"`
	Browser        string `json:"browser,omitempty"`
	OS             string `json:"os,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type RealtimeTrafficOutput struct {
	WebsiteID           string                `json:"website_id"`
	ActiveVisitors      uint64                `json:"active_visitors"`
	ActiveWindowMinutes int                   `json:"active_window_minutes"`
	StreamWindowMinutes int                   `json:"stream_window_minutes"`
	TotalRecentEvents   int64                 `json:"total_recent_events"`
	ActivePages         []RankedMetricOutput  `json:"active_pages"`
	ActiveReferrers     []RankedMetricOutput  `json:"active_referrers"`
	RecentEvents        []RealtimeEventOutput `json:"recent_events"`
	UntrustedDataNotice string                `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetRealtimeTraffic(ctx context.Context, p auth.Principal, in RealtimeTrafficInput) (RealtimeTrafficOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return RealtimeTrafficOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return RealtimeTrafficOutput{}, err
	}
	windowMins := clampInt(in.WindowMinutes, 30, 5, 60)
	limit := clampInt(in.Limit, defaultRealtimeLimit, 1, maxRealtimeLimit)
	now := s.now()
	start := now.Add(-time.Duration(windowMins) * time.Minute)

	activeCount, activeWindow, err := s.reader.GetActiveVisitors(ctx, p.ID, websiteID, now)
	if err != nil {
		return RealtimeTrafficOutput{}, err
	}
	totalRecent, recentRows, err := s.reader.ListRecentEvents(ctx, p.ID, websiteID, start, now, int32(limit))
	if err != nil {
		return RealtimeTrafficOutput{}, err
	}
	pages, _ := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
		PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "url_path",
		Start: start, End: now, Limit: 10,
	})
	refs, _ := s.reader.GetMetrics(ctx, mcpdomain.MetricsQueryParams{
		PrincipalID: p.ID, WebsiteID: websiteID, Dimension: "referrer_domain",
		Start: start, End: now, Limit: 5,
	})

	events := make([]RealtimeEventOutput, 0, len(recentRows))
	for _, r := range recentRows {
		kind := "pageview"
		if r.EventType == 2 {
			kind = "custom_event"
		}
		events = append(events, RealtimeEventOutput{
			EventType:      kind,
			URLPath:        mcpdomain.SanitizeExternalText(r.URLPath, 200),
			ReferrerDomain: mcpdomain.SanitizeExternalText(r.ReferrerDomain, 120),
			EventName:      mcpdomain.SanitizeExternalText(r.EventName, 100),
			UTMSource:      mcpdomain.SanitizeExternalText(r.UTMSource, 80),
			Country:        mcpdomain.SanitizeExternalText(r.Country, 32),
			Region:         mcpdomain.SanitizeExternalText(r.Region, 64),
			City:           mcpdomain.SanitizeExternalText(r.City, 64),
			Device:         mcpdomain.SanitizeExternalText(r.Device, 32),
			Browser:        mcpdomain.SanitizeExternalText(r.Browser, 48),
			OS:             mcpdomain.SanitizeExternalText(r.OS, 48),
			CreatedAt:      r.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	return RealtimeTrafficOutput{
		WebsiteID:           websiteID.String(),
		ActiveVisitors:      activeCount,
		ActiveWindowMinutes: activeWindow,
		StreamWindowMinutes: windowMins,
		TotalRecentEvents:   totalRecent,
		ActivePages:         formatRankedMetrics(pages, totalRecent, nil),
		ActiveReferrers:     formatRankedMetrics(refs, totalRecent, nil),
		RecentEvents:        events,
		UntrustedDataNotice: mcpdomain.UntrustedDataNotice,
	}, nil
}

// ---------- 6. get_lifetime_totals ----------

type LifetimeTotalsInput struct {
	WebsiteID string `json:"website_id" jsonschema:"Target website UUID"`
}

type LifetimeTotalsOutput struct {
	WebsiteID            string                 `json:"website_id"`
	Timezone             string                 `json:"timezone"`
	FirstDay             string                 `json:"first_day,omitempty"`
	ArchivedBefore       string                 `json:"archived_before,omitempty"`
	DetailAvailableSince string                 `json:"detail_available_since,omitempty"`
	HasArchivedHistory   bool                   `json:"has_archived_history"`
	Totals               mcpdomain.ComputedKPIs `json:"totals"`
}

func (s *OperationsService) GetLifetimeTotals(ctx context.Context, p auth.Principal, in LifetimeTotalsInput) (LifetimeTotalsOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return LifetimeTotalsOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return LifetimeTotalsOutput{}, err
	}
	snap, err := s.reader.GetLifetime(ctx, p.ID, websiteID)
	if err != nil {
		return LifetimeTotalsOutput{}, err
	}
	out := LifetimeTotalsOutput{
		WebsiteID:          snap.WebsiteID.String(),
		Timezone:           snap.Timezone,
		FirstDay:           snap.FirstDay,
		ArchivedBefore:     snap.ArchivedBefore,
		HasArchivedHistory: snap.HasArchivedHistory,
		Totals: mcpdomain.ComputeKPIs(
			snap.Pageviews,
			snap.Visitors,
			snap.Visits,
			snap.Events,
			snap.Bounces,
			snap.TotalDurationSec,
		),
	}
	if snap.DetailAvailableSince != nil {
		out.DetailAvailableSince = snap.DetailAvailableSince.UTC().Format(time.RFC3339)
	}
	return out, nil
}

// ---------- 7. get_campaign_links ----------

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

	return AnalyzeConversionOutput{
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

type ExperienceHealthInput struct {
	WebsiteID   string `json:"website_id" jsonschema:"Target website UUID"`
	Range       string `json:"range,omitempty" jsonschema:"Relative period: 24h, today, yesterday, 7d (default), 30d, 90d"`
	StartDate   string `json:"start_date,omitempty" jsonschema:"Optional inclusive start date (YYYY-MM-DD), overrides range"`
	EndDate     string `json:"end_date,omitempty" jsonschema:"Optional inclusive end date (YYYY-MM-DD), required with start_date"`
	Timezone    string `json:"timezone,omitempty" jsonschema:"Optional IANA timezone override"`
	ErrorStatus string `json:"error_status,omitempty" jsonschema:"Error issue status filter: open (default), resolved, ignored, or all"`
	URLPath     string `json:"url_path,omitempty" jsonschema:"Optional URL path filter for Core Web Vitals summary"`
	ErrorLimit  int    `json:"error_limit,omitempty" jsonschema:"Maximum error issues to return (default 20, max 50)"`
}

type ErrorIssueOutput struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Message          string `json:"message"`
	NormalizedStack  string `json:"normalized_stack,omitempty"`
	Status           string `json:"status"`
	Occurrences      int64  `json:"occurrences"`
	AffectedSessions int64  `json:"affected_sessions"`
	LastURLPath      string `json:"last_url_path,omitempty"`
	LastRelease      string `json:"last_release,omitempty"`
	FirstSeenAt      string `json:"first_seen_at"`
	LastSeenAt       string `json:"last_seen_at"`
}

type VitalMetricOutput struct {
	MetricName            string  `json:"metric_name"`
	Samples               int64   `json:"samples"`
	P50                   float64 `json:"p50"`
	P75                   float64 `json:"p75"`
	P95                   float64 `json:"p95"`
	GoodCount             int64   `json:"good_count"`
	NeedsImprovementCount int64   `json:"needs_improvement_count"`
	PoorCount             int64   `json:"poor_count"`
	GoodRate              float64 `json:"good_rate"`
	P75Rating             string  `json:"p75_rating"`
}

type VitalPathOutput struct {
	URLPath  string   `json:"url_path"`
	Samples  int64    `json:"samples"`
	LCPP75   *float64 `json:"lcp_p75,omitempty"`
	INPP75   *float64 `json:"inp_p75,omitempty"`
	CLSP75   *float64 `json:"cls_p75,omitempty"`
	FCPP75   *float64 `json:"fcp_p75,omitempty"`
	TTFBP75  *float64 `json:"ttfb_p75,omitempty"`
	PoorRate float64  `json:"poor_rate"`
}

type ExperienceHealthOutput struct {
	WebsiteID             string                   `json:"website_id"`
	Window                mcpdomain.ResolvedWindow `json:"window"`
	ErrorStatusFilter     string                   `json:"error_status_filter"`
	TotalErrorOccurrences int64                    `json:"total_error_occurrences"`
	ErrorIssues           []ErrorIssueOutput       `json:"error_issues"`
	VitalsTotalSamples    int64                    `json:"vitals_total_samples"`
	VitalsMetrics         []VitalMetricOutput      `json:"vitals_metrics"`
	VitalsByPath          []VitalPathOutput        `json:"vitals_by_path"`
	UntrustedDataNotice   string                   `json:"untrusted_data_notice"`
}

func (s *OperationsService) GetExperienceHealth(ctx context.Context, p auth.Principal, in ExperienceHealthInput) (ExperienceHealthOutput, error) {
	if err := requireScopes(p, "analytics:read"); err != nil {
		return ExperienceHealthOutput{}, err
	}
	websiteID, err := parseAuthorizedWebsiteUUID(p, in.WebsiteID)
	if err != nil {
		return ExperienceHealthOutput{}, err
	}
	tz, _ := s.resolveSiteTimezone(ctx, p.ID, websiteID, in.Timezone)
	win, err := mcpdomain.ResolveTimeRange(in.Range, in.StartDate, in.EndDate, tz, s.now())
	if err != nil {
		return ExperienceHealthOutput{}, err
	}
	status := strings.ToLower(strings.TrimSpace(in.ErrorStatus))
	if status == "" {
		status = "open"
	}
	limit := clampInt(in.ErrorLimit, defaultErrorIssuesLimit, 1, maxErrorIssuesLimit)

	var (
		issues     []mcpdomain.ErrorIssueSnapshot
		vitalsSnap mcpdomain.VitalsSnapshot
		issueErr   error
		vitalsErr  error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		issues, issueErr = s.reader.ListErrorIssues(ctx, p.ID, websiteID, status, win.Start, win.End, int32(limit))
	}()
	go func() {
		defer wg.Done()
		vitalsSnap, vitalsErr = s.reader.GetVitals(ctx, p.ID, websiteID, strings.TrimSpace(in.URLPath), win.Start, win.End)
	}()
	wg.Wait()

	if issueErr != nil {
		return ExperienceHealthOutput{}, issueErr
	}
	if vitalsErr != nil {
		return ExperienceHealthOutput{}, vitalsErr
	}

	var totalOcc int64
	outIssues := make([]ErrorIssueOutput, 0, len(issues))
	for _, iss := range issues {
		totalOcc += iss.Occurrences
		outIssues = append(outIssues, ErrorIssueOutput{
			ID:               iss.ID.String(),
			Name:             mcpdomain.SanitizeExternalText(iss.Name, 100),
			Message:          mcpdomain.SanitizeExternalText(iss.Message, maxBriefTextRunes),
			NormalizedStack:  mcpdomain.SanitizeExternalText(iss.NormalizedStack, maxStackRunes),
			Status:           iss.Status,
			Occurrences:      iss.Occurrences,
			AffectedSessions: iss.AffectedSessions,
			LastURLPath:      mcpdomain.SanitizeExternalText(iss.LastURLPath, 180),
			LastRelease:      mcpdomain.SanitizeExternalText(iss.LastRelease, 80),
			FirstSeenAt:      iss.FirstSeenAt.UTC().Format(time.RFC3339),
			LastSeenAt:       iss.LastSeenAt.UTC().Format(time.RFC3339),
		})
	}

	outMetrics := make([]VitalMetricOutput, 0, len(vitalsSnap.Metrics))
	for _, m := range vitalsSnap.Metrics {
		outMetrics = append(outMetrics, VitalMetricOutput{
			MetricName:            m.MetricName,
			Samples:               m.Samples,
			P50:                   mcpdomain.Round2(m.P50),
			P75:                   mcpdomain.Round2(m.P75),
			P95:                   mcpdomain.Round2(m.P95),
			GoodCount:             m.GoodCount,
			NeedsImprovementCount: m.NeedsImprovementCount,
			PoorCount:             m.PoorCount,
			GoodRate:              mcpdomain.Round2(m.GoodRate),
			P75Rating:             m.P75Rating,
		})
	}

	outPaths := make([]VitalPathOutput, 0, len(vitalsSnap.Paths))
	for _, vp := range vitalsSnap.Paths {
		outPaths = append(outPaths, VitalPathOutput{
			URLPath:  mcpdomain.SanitizeExternalText(vp.URLPath, 200),
			Samples:  vp.Samples,
			LCPP75:   roundPtr(vp.LCPP75),
			INPP75:   roundPtr(vp.INPP75),
			CLSP75:   roundPtr(vp.CLSP75),
			FCPP75:   roundPtr(vp.FCPP75),
			TTFBP75:  roundPtr(vp.TTFBP75),
			PoorRate: mcpdomain.Round2(vp.PoorRate),
		})
	}

	return ExperienceHealthOutput{
		WebsiteID:             websiteID.String(),
		Window:                win,
		ErrorStatusFilter:     status,
		TotalErrorOccurrences: totalOcc,
		ErrorIssues:           outIssues,
		VitalsTotalSamples:    vitalsSnap.TotalSamples,
		VitalsMetrics:         outMetrics,
		VitalsByPath:          outPaths,
		UntrustedDataNotice:   mcpdomain.UntrustedDataNotice,
	}, nil
}

func roundPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := mcpdomain.Round2(*p)
	return &v
}
