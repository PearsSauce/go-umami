package query

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
)

// ListWebsitesInput 为查询站点列表读用例入参。
type ListWebsitesInput struct {
	UserID uuid.UUID
	Limit  int32
	Offset int32
}

// ListWebsites 读用例经 RunReadTx 获取一致性只读视图，返回个人及所属团队全部可见站点（规范 §4.3）。
type ListWebsites struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

func NewListWebsites(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *ListWebsites {
	return &ListWebsites{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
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
		return err
	}); err != nil {
		return nil, fmt.Errorf("list websites: %w", err)
	}
	return sites, nil
}
