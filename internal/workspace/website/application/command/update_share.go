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
}

// UpdateShare 在单条事务内开启（生成随机 share_id）或关闭（清空 share_id）站点公开分享。
type UpdateShare struct {
	txMgr database.TransactionManager
	repo  websitedomain.Repository
}

func NewUpdateShare(txMgr database.TransactionManager, repo websitedomain.Repository) *UpdateShare {
	return &UpdateShare{txMgr: txMgr, repo: repo}
}

func (uc *UpdateShare) Handle(ctx context.Context, in UpdateShareInput) (websitedomain.Website, error) {
	now := time.Now().UTC()
	var updated websitedomain.Website
	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		nextShare := ""
		if in.Enabled {
			cur, err := uc.repo.FindByID(txCtx, in.WebsiteID)
			if err != nil {
				return err
			}
			if cur.UserID != in.UserID {
				return websitedomain.ErrWebsiteNotFound
			}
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
		var err error
		updated, err = uc.repo.SetShareID(txCtx, in.WebsiteID, in.UserID, nextShare, now)
		return err
	})
	if err != nil {
		return websitedomain.Website{}, fmt.Errorf("update website share: %w", err)
	}
	return updated, nil
}

func generateShareSlug() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate share slug: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
