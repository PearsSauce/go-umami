package query

import (
	"context"
	"strings"
	"sync"
	"time"

	mcpdomain "umami-go/internal/platform/mcp/domain"
	"umami-go/shared/infrastructure/http/auth"
)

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
