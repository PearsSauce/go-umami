package query

import (
	"context"
	"strings"

	"github.com/google/uuid"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/infrastructure/database"
)

// ListLinks 承载短链/像素清单及命中留痕只读查询用例。
type ListLinks struct {
	tx    database.TransactionManager
	perms linkdomain.WebsitePermissionReader
	repo  linkdomain.Repository
}

func NewListLinks(
	tx database.TransactionManager,
	perms linkdomain.WebsitePermissionReader,
	repo linkdomain.Repository,
) *ListLinks {
	return &ListLinks{tx: tx, perms: perms, repo: repo}
}

func (q *ListLinks) HandleListLinks(ctx context.Context, actorID, websiteID uuid.UUID, rawKind string) ([]linkdomain.Link, error) {
	kind := strings.ToLower(strings.TrimSpace(rawKind))
	if kind != "" && kind != "all" {
		v, err := linkdomain.ValidateKind(kind)
		if err != nil {
			return nil, err
		}
		kind = v
	} else {
		kind = ""
	}

	var items []linkdomain.Link
	if err := database.RunReadTx(ctx, q.tx, func(txCtx context.Context) error {
		level, pErr := q.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessRead {
			return linkdomain.ErrWebsiteForbidden
		}
		rows, lErr := q.repo.ListLinksByWebsite(txCtx, websiteID, kind)
		if lErr != nil {
			return lErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}

func (q *ListLinks) HandleListLinkHits(ctx context.Context, actorID, websiteID, linkID uuid.UUID, limit int32) ([]linkdomain.LinkHit, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var items []linkdomain.LinkHit
	if err := database.RunReadTx(ctx, q.tx, func(txCtx context.Context) error {
		level, pErr := q.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessRead {
			return linkdomain.ErrWebsiteForbidden
		}
		if _, fErr := q.repo.FindLinkByID(txCtx, websiteID, linkID); fErr != nil {
			return fErr
		}
		rows, lErr := q.repo.ListLinkHits(txCtx, websiteID, linkID, limit)
		if lErr != nil {
			return lErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}
