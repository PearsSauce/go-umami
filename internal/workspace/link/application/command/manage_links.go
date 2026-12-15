package command

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// ManageLinks 承载短链与追踪像素的增改删与公开访问计数落库用例（单事务边界，规范 §4.1）。
type ManageLinks struct {
	tx    database.TransactionManager
	perms linkdomain.WebsitePermissionReader
	repo  linkdomain.Repository
}

func NewManageLinks(
	tx database.TransactionManager,
	perms linkdomain.WebsitePermissionReader,
	repo linkdomain.Repository,
) *ManageLinks {
	return &ManageLinks{tx: tx, perms: perms, repo: repo}
}

type CreateLinkInput struct {
	ActorID   uuid.UUID
	WebsiteID uuid.UUID
	Kind      string
	Name      string
	Slug      string
	TargetURL string
}

func (c *ManageLinks) HandleCreateLink(ctx context.Context, in CreateLinkInput) (linkdomain.Link, error) {
	kind, err := linkdomain.ValidateKind(in.Kind)
	if err != nil {
		return linkdomain.Link{}, err
	}
	name, err := linkdomain.ValidateName(in.Name)
	if err != nil {
		return linkdomain.Link{}, err
	}
	slug, err := linkdomain.ValidateOrGenerateSlug(in.Slug)
	if err != nil {
		return linkdomain.Link{}, err
	}
	targetURL, err := linkdomain.ValidateTargetURL(kind, in.TargetURL)
	if err != nil {
		return linkdomain.Link{}, err
	}

	now := time.Now().UTC()
	var created linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		item, cErr := c.repo.CreateLink(txCtx, linkdomain.Link{
			ID:        idgen.MustNewV7(),
			WebsiteID: in.WebsiteID,
			Kind:      kind,
			Name:      name,
			Slug:      slug,
			TargetURL: targetURL,
			Enabled:   true,
			CreatedBy: in.ActorID,
			CreatedAt: now,
			UpdatedAt: now,
		})
		if cErr != nil {
			return cErr
		}
		created = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	return created, nil
}

type UpdateLinkInput struct {
	ActorID   uuid.UUID
	WebsiteID uuid.UUID
	LinkID    uuid.UUID
	Name      *string
	TargetURL *string
	Enabled   *bool
}

func (c *ManageLinks) HandleUpdateLink(ctx context.Context, in UpdateLinkInput) (linkdomain.Link, error) {
	var updated linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		existing, fErr := c.repo.FindLinkByID(txCtx, in.WebsiteID, in.LinkID)
		if fErr != nil {
			return fErr
		}
		name := existing.Name
		if in.Name != nil {
			v, vErr := linkdomain.ValidateName(*in.Name)
			if vErr != nil {
				return vErr
			}
			name = v
		}
		targetURL := existing.TargetURL
		if in.TargetURL != nil {
			v, vErr := linkdomain.ValidateTargetURL(existing.Kind, *in.TargetURL)
			if vErr != nil {
				return vErr
			}
			targetURL = v
		}
		enabled := existing.Enabled
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		item, uErr := c.repo.UpdateLink(txCtx, in.WebsiteID, in.LinkID, name, targetURL, enabled, time.Now().UTC())
		if uErr != nil {
			return uErr
		}
		updated = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	return updated, nil
}

func (c *ManageLinks) HandleDeleteLink(ctx context.Context, actorID, websiteID, linkID uuid.UUID) error {
	return database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		affected, dErr := c.repo.DeleteLink(txCtx, websiteID, linkID)
		if dErr != nil {
			return dErr
		}
		if affected == 0 {
			return linkdomain.ErrLinkNotFound
		}
		return nil
	})
}

// HandleHitAndResolve 在单事务内查找启用状态的短链/像素并原子累加计数与写入访问留痕。
func (c *ManageLinks) HandleHitAndResolve(
	ctx context.Context,
	slug, kind, rawReferer, userAgent string,
) (linkdomain.Link, error) {
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" {
		return linkdomain.Link{}, linkdomain.ErrLinkNotFound
	}
	ua := strings.TrimSpace(userAgent)
	if len(ua) > 256 {
		ua = ua[:256]
	}

	var found linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		item, fErr := c.repo.FindActiveLinkBySlug(txCtx, cleanSlug, kind)
		if fErr != nil {
			return fErr
		}
		if err := c.repo.IncrementLinkHitCount(txCtx, item.ID); err != nil {
			return err
		}
		if err := c.repo.InsertLinkHit(txCtx, linkdomain.LinkHit{
			ID:             idgen.MustNewV7(),
			LinkID:         item.ID,
			WebsiteID:      item.WebsiteID,
			ReferrerDomain: linkdomain.ExtractReferrerDomain(rawReferer),
			UserAgent:      ua,
			CreatedAt:      time.Now().UTC(),
		}); err != nil {
			return err
		}
		item.HitCount++
		found = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	return found, nil
}
