package query

import (
	"context"
	"sync"
	"time"

	mcpdomain "umami-go/internal/platform/mcp/domain"
	"umami-go/shared/infrastructure/http/auth"
)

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
	OpenIssueCount       int                       `json:"open_issue_count"`
	OpenErrorOccurrences int64                     `json:"open_error_occurrences"`
	TopOpenErrors        []BriefErrorSummaryOutput `json:"top_open_errors"`
	VitalsTotalSamples   int64                     `json:"vitals_total_samples"`
	CoreWebVitalsRatings []BriefVitalSummaryOutput `json:"core_web_vitals_ratings"`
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
