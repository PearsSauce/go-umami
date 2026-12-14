package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/internal/workspace/link/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// LinkRepo 实现 workspace.link 持久化契约；所有方法首行调用 inTx(ctx)。
type LinkRepo struct{}

func NewLinkRepo() *LinkRepo {
	return &LinkRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *LinkRepo) CreateLink(ctx context.Context, item linkdomain.Link) (linkdomain.Link, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return linkdomain.Link{}, err
	}
	row, err := db.New(tx).CreateLink(ctx, db.CreateLinkParams{
		ID:        item.ID,
		WebsiteID: item.WebsiteID,
		Kind:      item.Kind,
		Name:      item.Name,
		Slug:      item.Slug,
		TargetUrl: item.TargetURL,
		Enabled:   item.Enabled,
		CreatedBy: item.CreatedBy,
		CreatedAt: item.CreatedAt.UTC(),
		UpdatedAt: item.UpdatedAt.UTC(),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return linkdomain.Link{}, linkdomain.ErrSlugConflict
		}
		return linkdomain.Link{}, err
	}
	return toDomainLink(row), nil
}

func (r *LinkRepo) ListLinksByWebsite(ctx context.Context, websiteID uuid.UUID, kind string) ([]linkdomain.Link, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(tx).ListLinksByWebsite(ctx, db.ListLinksByWebsiteParams{
		WebsiteID: websiteID,
		Column2:   kind,
	})
	if err != nil {
		return nil, err
	}
	out := make([]linkdomain.Link, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomainLink(row))
	}
	return out, nil
}

func (r *LinkRepo) FindLinkByID(ctx context.Context, websiteID, linkID uuid.UUID) (linkdomain.Link, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return linkdomain.Link{}, err
	}
	row, err := db.New(tx).FindLinkByID(ctx, db.FindLinkByIDParams{
		WebsiteID: websiteID,
		ID:        linkID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return linkdomain.Link{}, linkdomain.ErrLinkNotFound
		}
		return linkdomain.Link{}, err
	}
	return toDomainLink(row), nil
}

func (r *LinkRepo) FindActiveLinkBySlug(ctx context.Context, slug, kind string) (linkdomain.Link, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return linkdomain.Link{}, err
	}
	row, err := db.New(tx).FindActiveLinkBySlug(ctx, db.FindActiveLinkBySlugParams{
		Slug: slug,
		Kind: kind,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return linkdomain.Link{}, linkdomain.ErrLinkNotFound
		}
		return linkdomain.Link{}, err
	}
	return toDomainLink(row), nil
}

func (r *LinkRepo) UpdateLink(
	ctx context.Context,
	websiteID, linkID uuid.UUID,
	name, targetURL string,
	enabled bool,
	updatedAt time.Time,
) (linkdomain.Link, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return linkdomain.Link{}, err
	}
	row, err := db.New(tx).UpdateLink(ctx, db.UpdateLinkParams{
		WebsiteID: websiteID,
		ID:        linkID,
		Name:      name,
		TargetUrl: targetURL,
		Enabled:   enabled,
		UpdatedAt: updatedAt.UTC(),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return linkdomain.Link{}, linkdomain.ErrLinkNotFound
		}
		return linkdomain.Link{}, err
	}
	return toDomainLink(row), nil
}

func (r *LinkRepo) DeleteLink(ctx context.Context, websiteID, linkID uuid.UUID) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).DeleteLink(ctx, db.DeleteLinkParams{
		WebsiteID: websiteID,
		ID:        linkID,
	})
}

func (r *LinkRepo) IncrementLinkHitCount(ctx context.Context, linkID uuid.UUID) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).IncrementLinkHitCount(ctx, linkID)
}

func (r *LinkRepo) InsertLinkHit(ctx context.Context, hit linkdomain.LinkHit) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).InsertLinkHit(ctx, db.InsertLinkHitParams{
		ID:             hit.ID,
		LinkID:         hit.LinkID,
		WebsiteID:      hit.WebsiteID,
		ReferrerDomain: hit.ReferrerDomain,
		UserAgent:      hit.UserAgent,
		CreatedAt:      hit.CreatedAt.UTC(),
	})
}

func (r *LinkRepo) ListLinkHits(ctx context.Context, websiteID, linkID uuid.UUID, limit int32) ([]linkdomain.LinkHit, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(tx).ListLinkHits(ctx, db.ListLinkHitsParams{
		WebsiteID: websiteID,
		LinkID:    linkID,
		Limit:     limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]linkdomain.LinkHit, 0, len(rows))
	for _, row := range rows {
		out = append(out, linkdomain.LinkHit{
			ID:             row.ID,
			LinkID:         row.LinkID,
			WebsiteID:      row.WebsiteID,
			ReferrerDomain: row.ReferrerDomain,
			UserAgent:      row.UserAgent,
			CreatedAt:      row.CreatedAt,
		})
	}
	return out, nil
}

func toDomainLink(row db.WorkspaceLink) linkdomain.Link {
	return linkdomain.Link{
		ID:        row.ID,
		WebsiteID: row.WebsiteID,
		Kind:      row.Kind,
		Name:      row.Name,
		Slug:      row.Slug,
		TargetURL: row.TargetUrl,
		Enabled:   row.Enabled,
		HitCount:  row.HitCount,
		CreatedBy: row.CreatedBy,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}
