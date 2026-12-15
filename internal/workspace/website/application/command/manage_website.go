package command

import (
	"context"
	"fmt"
	"log/slog"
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
	txMgr       database.TransactionManager
	repo        websitedomain.Repository
	teamPerm    websitedomain.TeamPermissionReader
	invalidator websitedomain.WebsiteCacheInvalidator
}

func NewUpdateWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *UpdateWebsite {
	return &UpdateWebsite{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *UpdateWebsite) WithCacheInvalidator(inv websitedomain.WebsiteCacheInvalidator) *UpdateWebsite {
	uc.invalidator = inv
	return uc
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
	if uc.invalidator != nil {
		uc.invalidator.InvalidateWebsite(ctx, updated.ID, updated.ShareID)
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
	txMgr       database.TransactionManager
	repo        websitedomain.Repository
	teamPerm    websitedomain.TeamPermissionReader
	invalidator websitedomain.WebsiteCacheInvalidator
}

func NewDeleteWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *DeleteWebsite {
	return &DeleteWebsite{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *DeleteWebsite) WithCacheInvalidator(inv websitedomain.WebsiteCacheInvalidator) *DeleteWebsite {
	uc.invalidator = inv
	return uc
}

func (uc *DeleteWebsite) Handle(ctx context.Context, in DeleteWebsiteInput) error {
	now := time.Now().UTC()
	var prevShareID string
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, uc.teamPerm); err != nil {
			return err
		}
		prevShareID = cur.ShareID
		return uc.repo.SoftDelete(txCtx, in.WebsiteID, now)
	}); err != nil {
		return fmt.Errorf("delete website: %w", err)
	}
	if uc.invalidator != nil {
		uc.invalidator.InvalidateWebsite(ctx, in.WebsiteID, prevShareID)
	}
	return nil
}

// ResetWebsiteInput 为清空站点统计数据但保留站点 ID 与跟踪配置的写用例入参。
type ResetWebsiteInput struct {
	UserID    uuid.UUID
	WebsiteID uuid.UUID
}

// ResetWebsite 在事务内清空全部统计与遥测表并写入 reset_at，在事务提交后于事务外删除已失联的 BlobStore 大对象（规范 §4.3）。
type ResetWebsite struct {
	txMgr       database.TransactionManager
	repo        websitedomain.Repository
	teamPerm    websitedomain.TeamPermissionReader
	purger      websitedomain.WebsiteDataPurger
	invalidator websitedomain.WebsiteCacheInvalidator
}

func NewResetWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
	purger websitedomain.WebsiteDataPurger,
) *ResetWebsite {
	return &ResetWebsite{
		txMgr:    txMgr,
		repo:     repo,
		teamPerm: teamPerm,
		purger:   purger,
	}
}

func (uc *ResetWebsite) WithCacheInvalidator(inv websitedomain.WebsiteCacheInvalidator) *ResetWebsite {
	uc.invalidator = inv
	return uc
}

func (uc *ResetWebsite) Handle(ctx context.Context, in ResetWebsiteInput) (websitedomain.Website, error) {
	now := time.Now().UTC()
	var updated websitedomain.Website
	var orphanBlobs []string

	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, uc.teamPerm); err != nil {
			return err
		}
		if uc.purger != nil {
			keys, purgeErr := uc.purger.PurgeWebsiteDataTx(txCtx, in.WebsiteID)
			if purgeErr != nil {
				return purgeErr
			}
			orphanBlobs = keys
		}
		updated, err = uc.repo.ResetTimestamp(txCtx, in.WebsiteID, now)
		return err
	}); err != nil {
		return websitedomain.Website{}, fmt.Errorf("reset website: %w", err)
	}

	// BlobStore 物理删除与共享缓存失效均严格在数据库事务提交后执行（规范 §4.3 & §4.4）。
	if uc.purger != nil && len(orphanBlobs) > 0 {
		if err := uc.purger.DeleteWebsiteBlobs(ctx, orphanBlobs); err != nil {
			slog.Warn("delete website blobs after reset failed", "website_id", in.WebsiteID.String(), "count", len(orphanBlobs), "error", err)
		}
	}
	if uc.invalidator != nil {
		uc.invalidator.InvalidateWebsite(ctx, updated.ID, updated.ShareID)
	}
	return updated, nil
}
