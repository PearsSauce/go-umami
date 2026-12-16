package command

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
)

// TransferWebsiteInput 为平台管理员执行站点过户（变更归属用户与可选归属团队）的写用例入参。
type TransferWebsiteInput struct {
	ActorID      uuid.UUID
	WebsiteID    uuid.UUID
	TargetUserID uuid.UUID
	TargetTeamID *uuid.UUID
}

// TransferWebsite 校验目标用户有效（存在且未禁用）与目标团队存在后，在单事务内原子变更站点归属，
// 并于事务外失效共享缓存与记录结构化审计日志（规范 §4.4、§9.2）。
type TransferWebsite struct {
	txMgr       database.TransactionManager
	repo        websitedomain.Repository
	dir         websitedomain.OwnershipDirectoryReader
	invalidator websitedomain.WebsiteCacheInvalidator
}

func NewTransferWebsite(
	txMgr database.TransactionManager,
	repo websitedomain.Repository,
	dir websitedomain.OwnershipDirectoryReader,
) *TransferWebsite {
	return &TransferWebsite{txMgr: txMgr, repo: repo, dir: dir}
}

func (uc *TransferWebsite) WithCacheInvalidator(inv websitedomain.WebsiteCacheInvalidator) *TransferWebsite {
	uc.invalidator = inv
	return uc
}

func (uc *TransferWebsite) Handle(ctx context.Context, in TransferWebsiteInput) (websitedomain.Website, error) {
	if in.TargetUserID == uuid.Nil {
		return websitedomain.Website{}, websitedomain.ErrInvalidTargetUser
	}
	now := time.Now().UTC()
	var (
		prevOwner uuid.UUID
		prevTeam  *uuid.UUID
		updated   websitedomain.Website
	)
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
		if err != nil {
			return err
		}
		prevOwner = cur.UserID
		prevTeam = cur.TeamID

		if uc.dir == nil {
			return fmt.Errorf("ownership directory reader is not configured")
		}
		targetUser, err := uc.dir.FindUserByID(txCtx, in.TargetUserID)
		if err != nil {
			if errors.Is(err, websitedomain.ErrInvalidTargetUser) {
				return websitedomain.ErrInvalidTargetUser
			}
			return err
		}
		if targetUser.Disabled {
			return websitedomain.ErrInvalidTargetUser
		}
		var targetTeamName string
		if in.TargetTeamID != nil {
			exists, tErr := uc.dir.TeamExists(txCtx, *in.TargetTeamID)
			if tErr != nil {
				return tErr
			}
			if !exists {
				return websitedomain.ErrInvalidTargetTeam
			}
			tMap, tErr := uc.dir.FindTeamsByIDs(txCtx, []uuid.UUID{*in.TargetTeamID})
			if tErr == nil {
				targetTeamName = tMap[*in.TargetTeamID].Name
			}
		}

		updated, err = uc.repo.TransferOwnership(txCtx, in.WebsiteID, in.TargetUserID, in.TargetTeamID, now)
		if err != nil {
			return err
		}
		updated.OwnerUsername = targetUser.Username
		updated.OwnerDisplayName = targetUser.DisplayName
		updated.OwnerEmail = targetUser.Email
		updated.TeamName = targetTeamName
		return nil
	}); err != nil {
		return websitedomain.Website{}, fmt.Errorf("transfer website: %w", err)
	}

	if uc.invalidator != nil {
		uc.invalidator.InvalidateWebsite(ctx, updated.ID, updated.ShareID)
	}
	slog.Info("admin transferred website ownership",
		"actor_id", in.ActorID,
		"website_id", updated.ID,
		"from_user_id", prevOwner,
		"to_user_id", updated.UserID,
		"from_team_id", prevTeam,
		"to_team_id", updated.TeamID,
	)
	return updated, nil
}
