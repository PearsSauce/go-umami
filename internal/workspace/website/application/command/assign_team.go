package command

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
)

// AssignTeamInput 用于将站点归属绑定至团队（TeamID 非空）或解绑回个人空间（TeamID 为空）。
type AssignTeamInput struct {
	UserID    uuid.UUID
	WebsiteID uuid.UUID
	TeamID    *uuid.UUID
	AsAdmin   bool
}

// AssignTeam 校验当前站点写权限与目标团队写权限后，原子变更站点团队归属。
type AssignTeam struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

func NewAssignTeam(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *AssignTeam {
	return &AssignTeam{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *AssignTeam) Handle(ctx context.Context, in AssignTeamInput) (websitedomain.Website, error) {
	now := time.Now().UTC()
	var updated websitedomain.Website
	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, in.AsAdmin, uc.teamPerm); err != nil {
			return err
		}
		if in.TeamID != nil && !in.AsAdmin {
			level, permErr := uc.teamPerm.CheckTeamAccess(txCtx, *in.TeamID, in.UserID)
			if permErr != nil {
				return permErr
			}
			if level < websitedomain.TeamAccessWrite {
				return websitedomain.ErrWebsiteForbidden
			}
		}
		updated, err = uc.repo.AssignTeam(txCtx, in.WebsiteID, in.TeamID, now)
		return err
	})
	if err != nil {
		return websitedomain.Website{}, fmt.Errorf("assign website team: %w", err)
	}
	return updated, nil
}
