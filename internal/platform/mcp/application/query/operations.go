package query

import (
	"context"
	"fmt"
	"strings"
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
