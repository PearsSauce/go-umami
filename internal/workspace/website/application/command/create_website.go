package command

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// CreateWebsiteInput 为创建站点写用例的入参。
type CreateWebsiteInput struct {
	UserID         uuid.UUID
	TeamID         *uuid.UUID
	Name           string
	Domain         string
	ReportTimezone string
}

// CreateWebsite 写用例拥有事务边界，统一经 database.RunTx 执行（规范 §4.3）。
type CreateWebsite struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

func NewCreateWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *CreateWebsite {
	return &CreateWebsite{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *CreateWebsite) Handle(ctx context.Context, in CreateWebsiteInput) (websitedomain.Website, error) {
	site, err := websitedomain.NewWebsite(
		idgen.MustNewV7(),
		in.UserID,
		in.TeamID,
		in.Name,
		in.Domain,
		in.ReportTimezone,
		time.Now().UTC(),
	)
	if err != nil {
		return websitedomain.Website{}, fmt.Errorf("validate website: %w", err)
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if in.TeamID != nil {
			level, permErr := uc.teamPerm.CheckTeamAccess(txCtx, *in.TeamID, in.UserID)
			if permErr != nil {
				return permErr
			}
			if level < websitedomain.TeamAccessWrite {
				return websitedomain.ErrWebsiteForbidden
			}
		}
		return uc.repo.Create(txCtx, site)
	}); err != nil {
		return websitedomain.Website{}, fmt.Errorf("persist website: %w", err)
	}
	return site, nil
}
