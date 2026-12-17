package query

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	mcpdomain "umami-go/internal/platform/mcp/domain"
	"umami-go/shared/infrastructure/http/auth"
)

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
