package command

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
)

// UpdateWebsiteInput 为编辑站点名称、域名与主报表时区的写用例入参。
// 非空指针字段参与覆盖更新，缺省字段沿用站点当前值。
type UpdateWebsiteInput struct {
	UserID         uuid.UUID
	WebsiteID      uuid.UUID
	Name           *string
	Domain         *string
	ReportTimezone *string
}

// UpdateWebsite 在单条事务内校验写权限与领域判据并更新站点基础配置（规范 §4.3）。
type UpdateWebsite struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

func NewUpdateWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *UpdateWebsite {
	return &UpdateWebsite{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *UpdateWebsite) Handle(ctx context.Context, in UpdateWebsiteInput) (websitedomain.Website, error) {
	now := time.Now().UTC()
	var updated websitedomain.Website
	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, uc.teamPerm); err != nil {
			return err
		}
		nextName := cur.Name
		if in.Name != nil {
			nextName = *in.Name
		}
		nextDomain := cur.Domain
		if in.Domain != nil {
			nextDomain = *in.Domain
		}
		nextTZ := cur.ReportTimezone
		if in.ReportTimezone != nil {
			nextTZ = *in.ReportTimezone
		}
		cleanName, cleanDomain, cleanTZ, err := websitedomain.ValidateFields(nextName, nextDomain, nextTZ)
		if err != nil {
			return err
		}
		updated, err = uc.repo.Update(txCtx, in.WebsiteID, cleanName, cleanDomain, cleanTZ, now)
		return err
	})
	if err != nil {
		return websitedomain.Website{}, fmt.Errorf("update website: %w", err)
	}
	return updated, nil
}

// DeleteWebsiteInput 为软删除站点的写用例入参。
type DeleteWebsiteInput struct {
	UserID    uuid.UUID
	WebsiteID uuid.UUID
}

// DeleteWebsite 在单条事务内校验写权限并软删除站点，同时即时清空公开分享标识。
type DeleteWebsite struct {
	txMgr    database.TransactionManager
	repo     websitedomain.Repository
	teamPerm websitedomain.TeamPermissionReader
}

func NewDeleteWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *DeleteWebsite {
	return &DeleteWebsite{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *DeleteWebsite) Handle(ctx context.Context, in DeleteWebsiteInput) error {
	now := time.Now().UTC()
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, uc.teamPerm); err != nil {
			return err
		}
		return uc.repo.SoftDelete(txCtx, in.WebsiteID, now)
	}); err != nil {
		return fmt.Errorf("delete website: %w", err)
	}
	return nil
}
