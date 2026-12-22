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
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

// FindByIDForUpdate 在授权、清理之前锁定当前站点，确保在途批刷只能在清理之前提交或在清理之后复查。
func (r *WebsiteRepo) FindByIDForUpdate(ctx context.Context, id uuid.UUID) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	row, err := q.GetWebsiteForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("lock website for update: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

// FindLifecycleByID 查询包含软删除与重置时间的站点生命周期元数据，供汇总引擎避免因单站软删阻塞全站批次。
func (r *WebsiteRepo) FindLifecycleByID(ctx context.Context, id uuid.UUID) (websitedomain.WebsiteLifecycle, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.WebsiteLifecycle{}, err
	}
	row, err := q.GetWebsiteLifecycleByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.WebsiteLifecycle{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.WebsiteLifecycle{}, fmt.Errorf("select website lifecycle by id: %w", err)
	}
	return mapWebsiteLifecycle(row.ID, row.ReportTimezone, row.ResetAt, row.DeletedAt), nil
}

// LockActiveWebsiteResets 按 ID 顺序持有共享行锁至批刷提交，避免读取水位后站点被并发重置或删除。
// 缺失或软删站点不返回，活动站点未重置时返回零时间。
func (r *WebsiteRepo) LockActiveWebsiteResets(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.LockActiveWebsiteResets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock active website resets: %w", err)
	}
	out := make(map[uuid.UUID]time.Time, len(rows))
	for _, row := range rows {
		out[row.ID] = row.ResetAt.Time.UTC()
	}
	return out, nil
}

func mapWebsiteLifecycle(id uuid.UUID, reportTZ string, resetAt, deletedAt pgtype.Timestamptz) websitedomain.WebsiteLifecycle {
	lc := websitedomain.WebsiteLifecycle{
		ID:             id,
		ReportTimezone: reportTZ,
	}
	if resetAt.Valid {
		t := resetAt.Time.UTC()
		lc.ResetAt = &t
	}
	if deletedAt.Valid {
		t := deletedAt.Time.UTC()
		lc.DeletedAt = &t
	}
	return lc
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
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) Update(ctx context.Context, websiteID uuid.UUID, name, domain, reportTZ string, updatedAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	row, err := q.UpdateWebsite(ctx, db.UpdateWebsiteParams{
		ID:             websiteID,
		Name:           name,
		Domain:         domain,
		ReportTimezone: reportTZ,
		UpdatedAt:      updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("update website: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) ResetTimestamp(ctx context.Context, websiteID uuid.UUID, resetAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	row, err := q.ResetWebsiteTimestamp(ctx, db.ResetWebsiteTimestampParams{
		ID:      websiteID,
		ResetAt: pgtype.Timestamptz{Time: resetAt, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("reset website timestamp: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) SoftDelete(ctx context.Context, websiteID uuid.UUID, deletedAt time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	rows, err := q.SoftDeleteWebsite(ctx, db.SoftDeleteWebsiteParams{
		ID:        websiteID,
		DeletedAt: pgtype.Timestamptz{Time: deletedAt, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("soft delete website: %w", err)
	}
	if rows == 0 {
		return websitedomain.ErrWebsiteNotFound
	}
	return nil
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
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) SetShareIDByID(ctx context.Context, websiteID uuid.UUID, shareID string, updatedAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	var nullableShare pgtype.Text
	if shareID != "" {
		nullableShare = pgtype.Text{String: shareID, Valid: true}
	}
	row, err := q.UpdateWebsiteShareIDByID(ctx, db.UpdateWebsiteShareIDByIDParams{
		ID:        websiteID,
		ShareID:   nullableShare,
		UpdatedAt: updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("update website share_id by id: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) AssignTeam(ctx context.Context, websiteID uuid.UUID, teamID *uuid.UUID, updatedAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	var nullableTeam pgtype.UUID
	if teamID != nil {
		nullableTeam = pgtype.UUID{Bytes: *teamID, Valid: true}
	}
	row, err := q.AssignWebsiteTeam(ctx, db.AssignWebsiteTeamParams{
		ID:        websiteID,
		TeamID:    nullableTeam,
		UpdatedAt: updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("assign website team: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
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
		out = append(out, mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt))
	}
	return out, nil
}

func (r *WebsiteRepo) ListVisible(ctx context.Context, userID uuid.UUID, teamIDs []uuid.UUID, limit, offset int32) ([]websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if teamIDs == nil {
		teamIDs = []uuid.UUID{}
	}
	rows, err := q.ListVisibleWebsites(ctx, db.ListVisibleWebsitesParams{
		UserID:  userID,
		Column2: teamIDs,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list visible websites: %w", err)
	}
	out := make([]websitedomain.Website, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt))
	}
	return out, nil
}

func (r *WebsiteRepo) ListAll(ctx context.Context, limit, offset int32) ([]websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListAllWebsites(ctx, db.ListAllWebsitesParams{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list all websites: %w", err)
	}
	out := make([]websitedomain.Website, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt))
	}
	return out, nil
}

func (r *WebsiteRepo) CountAll(ctx context.Context) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	total, err := q.CountAllWebsites(ctx)
	if err != nil {
		return 0, fmt.Errorf("count all websites: %w", err)
	}
	return total, nil
}

func (r *WebsiteRepo) TransferOwnership(ctx context.Context, websiteID, userID uuid.UUID, teamID *uuid.UUID, updatedAt time.Time) (websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return websitedomain.Website{}, err
	}
	var nullableTeam pgtype.UUID
	if teamID != nil {
		nullableTeam = pgtype.UUID{Bytes: *teamID, Valid: true}
	}
	row, err := q.TransferWebsiteOwnership(ctx, db.TransferWebsiteOwnershipParams{
		ID:        websiteID,
		UserID:    userID,
		TeamID:    nullableTeam,
		UpdatedAt: updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return websitedomain.Website{}, websitedomain.ErrWebsiteNotFound
		}
		return websitedomain.Website{}, fmt.Errorf("transfer website ownership: %w", err)
	}
	return mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt), nil
}

func (r *WebsiteRepo) ListByTeam(ctx context.Context, teamID uuid.UUID) ([]websitedomain.Website, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListWebsitesByTeam(ctx, pgtype.UUID{Bytes: teamID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("list websites by team: %w", err)
	}
	out := make([]websitedomain.Website, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapWebsite(row.ID, row.UserID, row.TeamID, row.Name, row.Domain, row.ShareID, row.ReportTimezone, row.ResetAt, row.CreatedAt, row.UpdatedAt))
	}
	return out, nil
}

func (r *WebsiteRepo) CountByTeamIDs(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(teamIDs) == 0 {
		return map[uuid.UUID]int64{}, nil
	}
	rows, err := q.CountWebsitesByTeamIDs(ctx, teamIDs)
	if err != nil {
		return nil, fmt.Errorf("count websites by team ids: %w", err)
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		if row.TeamID.Valid {
			out[uuid.UUID(row.TeamID.Bytes)] = row.SiteCount
		}
	}
	return out, nil
}

func (r *WebsiteRepo) DetachTeam(ctx context.Context, teamID uuid.UUID, updatedAt time.Time) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	affected, err := q.DetachTeamWebsites(ctx, db.DetachTeamWebsitesParams{
		TeamID:    pgtype.UUID{Bytes: teamID, Valid: true},
		UpdatedAt: updatedAt,
	})
	if err != nil {
		return 0, fmt.Errorf("detach team websites: %w", err)
	}
	return affected, nil
}

func mapWebsite(
	id, userID uuid.UUID,
	teamID pgtype.UUID,
	name, domainName string,
	shareID pgtype.Text,
	reportTZ string,
	resetAt pgtype.Timestamptz,
	createdAt, updatedAt time.Time,
) websitedomain.Website {
	var tid *uuid.UUID
	if teamID.Valid {
		v := uuid.UUID(teamID.Bytes)
		tid = &v
	}
	var resetPtr *time.Time
	if resetAt.Valid {
		t := resetAt.Time.UTC()
		resetPtr = &t
	}
	return websitedomain.Website{
		ID:             id,
		UserID:         userID,
		TeamID:         tid,
		Name:           name,
		Domain:         domainName,
		ShareID:        shareID.String,
		ReportTimezone: reportTZ,
		ResetAt:        resetPtr,
		CreatedAt:      createdAt,
		UpdatedAt:      updatedAt,
	}
}
