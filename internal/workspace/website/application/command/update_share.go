package command

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
)

// UpdateShareInput 控制站点公开分享开关（同一布尔两方向合为一条 PATCH，通则 §6.2）。
type UpdateShareInput struct {
	UserID    uuid.UUID
	WebsiteID uuid.UUID
	Enabled   bool
	AsAdmin   bool
}

// UpdateShare 在单条事务内开启（生成随机 share_id）或关闭（清空 share_id）站点公开分享。
type UpdateShare struct {
	txMgr       database.TransactionManager
	repo        websitedomain.Repository
	teamPerm    websitedomain.TeamPermissionReader
	invalidator websitedomain.WebsiteCacheInvalidator
}

func NewUpdateShare(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	teamPerm websitedomain.TeamPermissionReader,
) *UpdateShare {
	return &UpdateShare{txMgr: txMgr, repo: repo, teamPerm: teamPerm}
}

func (uc *UpdateShare) WithCacheInvalidator(inv websitedomain.WebsiteCacheInvalidator) *UpdateShare {
	uc.invalidator = inv
	return uc
}

func (uc *UpdateShare) Handle(ctx context.Context, in UpdateShareInput) (websitedomain.Website, error) {
	now := time.Now().UTC()
	var updated websitedomain.Website
	var prevShareID string
	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		if err := authorizeWebsiteWrite(txCtx, cur, in.UserID, in.AsAdmin, uc.teamPerm); err != nil {
			return err
		}
		prevShareID = cur.ShareID
		nextShare := ""
		if in.Enabled {
			if cur.ShareID != "" {
				updated = cur
				return nil
			}
			slug, genErr := generateShareSlug()
			if genErr != nil {
				return genErr
			}
			nextShare = slug
		}
		updated, err = uc.repo.SetShareIDByID(txCtx, in.WebsiteID, nextShare, now)
		return err
	})
	if err != nil {
		return websitedomain.Website{}, fmt.Errorf("update website share: %w", err)
	}
	if uc.invalidator != nil {
		uc.invalidator.InvalidateWebsite(ctx, updated.ID, prevShareID, updated.ShareID)
	}
	return updated, nil
}

func authorizeWebsiteWrite(
	ctx context.Context,
	site websitedomain.Website,
	actorID uuid.UUID,
	asAdmin bool,
	teamPerm websitedomain.TeamPermissionReader,
) error {
	if asAdmin || site.UserID == actorID {
		return nil
	}
	if site.TeamID == nil {
		return websitedomain.ErrWebsiteNotFound
	}
	level, err := teamPerm.CheckTeamAccess(ctx, *site.TeamID, actorID)
	if err != nil {
		return err
	}
	switch {
	case level >= websitedomain.TeamAccessWrite:
		return nil
	case level == websitedomain.TeamAccessRead:
		return websitedomain.ErrWebsiteForbidden
	default:
		return websitedomain.ErrWebsiteNotFound
	}
}

// authorizeWebsiteManage 校验高危站点动作（删除站点、清空统计数据）：仅站点所有者、团队所有者/管理员或平台管理员可执行。
func authorizeWebsiteManage(
	ctx context.Context,
	site websitedomain.Website,
	actorID uuid.UUID,
	asAdmin bool,
	teamPerm websitedomain.TeamPermissionReader,
) error {
	if asAdmin || site.UserID == actorID {
		return nil
	}
	if site.TeamID == nil {
		return websitedomain.ErrWebsiteNotFound
	}
	level, err := teamPerm.CheckTeamAccess(ctx, *site.TeamID, actorID)
	if err != nil {
		return err
	}
	switch {
	case level >= websitedomain.TeamAccessManage:
		return nil
	case level >= websitedomain.TeamAccessRead:
		return websitedomain.ErrWebsiteForbidden
	default:
		return websitedomain.ErrWebsiteNotFound
	}
}

func generateShareSlug() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate share slug: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
