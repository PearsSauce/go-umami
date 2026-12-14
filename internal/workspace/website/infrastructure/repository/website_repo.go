package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/internal/workspace/website/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// WebsiteRepo 实现 workspace.website 仓储接口。
// 每个方法首行通过 inTx(ctx) 取事务句柄，缺失事务立即返回 ErrNoTx（规范 §4.2）。
type WebsiteRepo struct{}

func NewWebsiteRepo() *WebsiteRepo {
	return &WebsiteRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *WebsiteRepo) Create(ctx context.Context, w websitedomain.Website) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	var teamID pgtype.UUID
	if w.TeamID != nil {
		teamID = pgtype.UUID{Bytes: *w.TeamID, Valid: true}
	}
	var shareID pgtype.Text
	if w.ShareID != "" {
		shareID = pgtype.Text{String: w.ShareID, Valid: true}
	}
	if err := q.CreateWebsite(ctx, db.CreateWebsiteParams{
		ID:             w.ID,
		UserID:         w.UserID,
		TeamID:         teamID,
		Name:           w.Name,
		Domain:         w.Domain,
		ShareID:        shareID,
		ReportTimezone: w.ReportTimezone,
		CreatedAt:      w.CreatedAt,
		UpdatedAt:      w.UpdatedAt,
	}); err != nil {
		return fmt.Errorf("insert website: %w", err)
	}
	return nil
}

func (r *WebsiteRepo) FindByID(ctx context.Context, id uuid.UUID) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	row, err := q.GetWebsiteByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("select website by id: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) FindByShareID(ctx context.Context, shareID string) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	row, err := q.GetWebsiteByShareID(ctx, pgtype.Text{String: shareID, Valid: shareID != ""})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("select website by share_id: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) SetShareID(ctx context.Context, websiteID, userID uuid.UUID, shareID string, updatedAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	var nullableShare pgtype.Text
	if shareID != "" {
		nullableShare = pgtype.Text{String: shareID, Valid: true}
	}
	row, err := q.UpdateWebsiteShareID(ctx, db.UpdateWebsiteShareIDParams{
		ID:        websiteID,
		ShareID:   nullableShare,
		UpdatedAt: updatedAt,
		UserID:    userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("update website share_id: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListWebsitesByUser(ctx, db.ListWebsitesByUserParams{
		UserID: userID,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list websites by user: %w", err)
	}
	out := make([]websitedomain.Website, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.CreatedAt, row.UpdatedAt))
	}
	return out, nil
}

func mapWebsite(
	id, userID uuid.UUID,
	teamID pgtype.UUID,
	name, domainName string,
	shareID pgtype.Text,
	reportTZ string,
	createdAt, updatedAt time.Time,
) websitedomain.Website {
	var tid *uuid.UUID
	if teamID.Valid {
		v := uuid.UUID(teamID.Bytes)
		tid = &v
	}
	return websitedomain.Website{
		ID:             id,
		UserID:         userID,
		TeamID:         tid,
		Name:           name,
		Domain:         domainName,
		ShareID:        shareID.String,
		ReportTimezone: reportTZ,
		CreatedAt:      createdAt,
		UpdatedAt:      updatedAt,
	}
}
