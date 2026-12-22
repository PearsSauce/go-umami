package query

import (
	"testing"
	"time"

	"github.com/google/uuid"

	overviewdomain "umami-go/internal/analytics/overview/domain"
)

func TestSharedOverviewCacheKeepsExactRange(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 30, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	first := buildSharedOverviewCacheKey("sample", "UTC", start, end, false, nil)
	second := buildSharedOverviewCacheKey("sample", "UTC", start.Add(time.Microsecond), end, false, nil)
	if first == second {
		t.Fatal("queries straddling a detail cutoff within one minute must use different cache keys")
	}
}

func TestSharedLifetimeCacheChecksCoverageAndScope(t *testing.T) {
	scope := overviewdomain.ShareScope{WebsiteID: uuid.New(), ReportTimezone: "UTC"}
	cached := overviewdomain.SiteLifetimeTotals{WebsiteID: scope.WebsiteID, Timezone: scope.ReportTimezone}
	cov := overviewdomain.SiteDataCoverage{}
	if !matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("unchanged site should reuse cached totals")
	}
	cutoff := time.Date(2026, 1, 1, 12, 30, 0, 0, time.UTC)
	cov.HasArchivedHistory = true
	cov.DetailAvailableSince = &cutoff
	if matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("first GC must invalidate pre-GC totals")
	}
	applyLifetimeCoverage(&cached, cov)
	same := cutoff.In(time.FixedZone("UTC+1", 3600))
	cov.DetailAvailableSince = &same
	if !matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("timezone serialization should preserve the cutoff instant")
	}
	later := cutoff.Add(time.Microsecond)
	cov.DetailAvailableSince = &later
	if matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("advancing GC must invalidate totals")
	}
	applyLifetimeCoverage(&cached, cov)
	cov.HistoryGap = true
	if matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("detecting missing history must invalidate totals")
	}
	applyLifetimeCoverage(&cached, cov)
	scope.WebsiteID = uuid.New()
	if matchesLifetimeCoverage(&cached, scope, cov) {
		t.Fatal("reassigning the share slug must invalidate totals")
	}
}
