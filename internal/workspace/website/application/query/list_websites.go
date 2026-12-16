package query

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
	"umami-go/shared/infrastructure/http/auth"
)

// ListWebsitesInput 为查询站点列表读用例入参。
type ListWebsitesInput struct {
	UserID uuid.UUID
	Limit  int32
	Offset int32
}

// AdminListWebsitesResult 返回平台管理员全站托管站点视图与总数。
type AdminListWebsitesResult struct {
	Items []websitedomain.Website `json:"items"`
	Total int64                   `json:"total"`
}

// ListWebsites 读用例经 RunReadTx 获取一致性只读视图，支持客户面（个人+所属团队）与管理面（全站托管）双口径（规范 §4.3）。
type ListWebsites struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
	dir      websitedomain.OwnershipDirectoryReader
}

func NewListWebsites(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *ListWebsites {
	return &ListWebsites{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

// WithOwnershipDirectory 挂载归属用户与团队元数据目录窄口，用于列表补齐归属名称与邮箱。
func (uc *ListWebsites) WithOwnershipDirectory(dir websitedomain.OwnershipDirectoryReader) *ListWebsites {
	uc.dir = dir
	return uc
}

func (uc *ListWebsites) Handle(ctx context.Context, in ListWebsitesInput) ([]websitedomain.Website, error) {
	limit := in.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	var sites []websitedomain.Website
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		teamIDs, err := uc.teamPerm.ListUserTeamIDs(txCtx, in.UserID)
		if err != nil {
			return err
		}
		sites, err = uc.repo.ListVisible(txCtx, in.UserID, teamIDs, limit, offset)
		if err != nil {
			return err
		}
		filtered := make([]websitedomain.Website, 0, len(sites))
		for _, s := range sites {
			if auth.IsWebsiteAllowed(ctx, in.UserID, s.ID) {
				filtered = append(filtered, s)
			}
		}
		sites = filtered
		return enrichOwnership(txCtx, uc.dir, sites, false)
	}); err != nil {
		return nil, fmt.Errorf("list websites: %w", err)
	}
	return sites, nil
}

// HandleAdminAll 返回平台全量未删除托管站点及其归属用户（含邮箱）与所属团队名称。
func (uc *ListWebsites) HandleAdminAll(ctx context.Context, limit, offset int32) (AdminListWebsitesResult, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	var out AdminListWebsitesResult
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		total, err := uc.repo.CountAll(txCtx)
		if err != nil {
			return err
		}
		sites, err := uc.repo.ListAll(txCtx, limit, offset)
		if err != nil {
			return err
		}
		if err := enrichOwnership(txCtx, uc.dir, sites, true); err != nil {
			return err
		}
		out = AdminListWebsitesResult{
			Items: sites,
			Total: total,
		}
		return nil
	}); err != nil {
		return AdminListWebsitesResult{}, fmt.Errorf("list all websites: %w", err)
	}
	return out, nil
}

func enrichOwnership(
	ctx context.Context,
	dir websitedomain.OwnershipDirectoryReader,
	sites []websitedomain.Website,
	includeEmail bool,
) error {
	if dir == nil || len(sites) == 0 {
		return nil
	}
	userIDSet := make(map[uuid.UUID]struct{}, len(sites))
	teamIDSet := make(map[uuid.UUID]struct{})
	userIDs := make([]uuid.UUID, 0, len(sites))
	teamIDs := make([]uuid.UUID, 0)
	for _, s := range sites {
		if _, ok := userIDSet[s.UserID]; !ok {
			userIDSet[s.UserID] = struct{}{}
			userIDs = append(userIDs, s.UserID)
		}
		if s.TeamID != nil {
			if _, ok := teamIDSet[*s.TeamID]; !ok {
				teamIDSet[*s.TeamID] = struct{}{}
				teamIDs = append(teamIDs, *s.TeamID)
			}
		}
	}
	usersMap, err := dir.FindUsersByIDs(ctx, userIDs)
	if err != nil {
		return err
	}
	var teamsMap map[uuid.UUID]websitedomain.TeamSummary
	if len(teamIDs) > 0 {
		teamsMap, err = dir.FindTeamsByIDs(ctx, teamIDs)
		if err != nil {
			return err
		}
	}
	for i := range sites {
		if u, ok := usersMap[sites[i].UserID]; ok {
			sites[i].OwnerUsername = u.Username
			sites[i].OwnerDisplayName = u.DisplayName
			if includeEmail {
				sites[i].OwnerEmail = u.Email
			}
		}
		if sites[i].TeamID != nil {
			if t, ok := teamsMap[*sites[i].TeamID]; ok {
				sites[i].TeamName = t.Name
			}
		}
	}
	return nil
}
