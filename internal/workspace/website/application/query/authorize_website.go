package query

import (
	"context"
	"errors"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/http/auth"
)

// WebsiteAccessLevel 描述主体对单个站点的统一授权等级。
type WebsiteAccessLevel uint8

const (
	WebsiteAccessNone WebsiteAccessLevel = iota
	WebsiteAccessRead
	WebsiteAccessWrite
)

// AdminInspectMode 控制非归属成员的平台管理员只读巡检放行范围。
type AdminInspectMode uint8

const (
	// AdminInspectReadAllowed 放行交互式管理员与显式授权 admin:analytics:read 的管理员只读密钥。
	AdminInspectReadAllowed AdminInspectMode = iota
	// AdminInspectInteractiveOnly 仅放行交互式平台管理员（如自定义看板巡检），拒绝只读分析 API Key。
	AdminInspectInteractiveOnly
)

// WebsiteAccessGrant 承载站点归属校验后的站点摘要与授权等级。
type WebsiteAccessGrant struct {
	Website websitedomain.Website
	Level   WebsiteAccessLevel
}

// AuthorizeWebsiteAccess 在调用方已开启的事务内执行统一多租户站点鉴权：
// 1. 先校验 API Key 站点白名单（仅收敛授权，不放大权限）；
// 2. 再依次判定站点所有者、所属团队成员读写角色与平台管理员只读巡检边界；
// 3. 站点不存在时返回 websitedomain.ErrWebsiteNotFound，无权访问返回 WebsiteAccessNone（无错），由各域适配器映射为本域错误。
func AuthorizeWebsiteAccess(
	ctx context.Context,
	sites websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
	principalID, websiteID uuid.UUID,
	inspectMode AdminInspectMode,
) (WebsiteAccessGrant, error) {
	if !auth.IsWebsiteAllowed(ctx, principalID, websiteID) {
		return WebsiteAccessGrant{Level: WebsiteAccessNone}, nil
	}
	site, err := sites.FindByID(ctx, websiteID)
	if err != nil {
		if errors.Is(err, websitedomain.ErrWebsiteNotFound) {
			return WebsiteAccessGrant{Level: WebsiteAccessNone}, websitedomain.ErrWebsiteNotFound
		}
		return WebsiteAccessGrant{}, err
	}
	if site.UserID == principalID {
		return WebsiteAccessGrant{Website: site, Level: WebsiteAccessWrite}, nil
	}
	if site.TeamID != nil && teamPerm != nil {
		lvl, tErr := teamPerm.CheckTeamAccess(ctx, *site.TeamID, principalID)
		if tErr != nil {
			return WebsiteAccessGrant{}, tErr
		}
		switch lvl {
		case websitedomain.TeamAccessManage, websitedomain.TeamAccessWrite:
			return WebsiteAccessGrant{Website: site, Level: WebsiteAccessWrite}, nil
		case websitedomain.TeamAccessRead:
			return WebsiteAccessGrant{Website: site, Level: WebsiteAccessRead}, nil
		}
	}
	switch inspectMode {
	case AdminInspectReadAllowed:
		if auth.IsAdminReadInspect(ctx, principalID) {
			return WebsiteAccessGrant{Website: site, Level: WebsiteAccessRead}, nil
		}
	case AdminInspectInteractiveOnly:
		if auth.IsAdminInspect(ctx, principalID) {
			return WebsiteAccessGrant{Website: site, Level: WebsiteAccessRead}, nil
		}
	}
	return WebsiteAccessGrant{Website: site, Level: WebsiteAccessNone}, nil
}
