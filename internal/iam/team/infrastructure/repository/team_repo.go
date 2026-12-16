package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/internal/iam/team/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// TeamRepo 实现 iam.team 仓储接口；每个方法首行强制调用 inTx(ctx) 取用事务句柄（规范 §4.2）。
type TeamRepo struct{}

func NewTeamRepo() *TeamRepo {
	return &TeamRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *TeamRepo) CreateTeam(ctx context.Context, t teamdomain.Team) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateTeam(ctx, db.CreateTeamParams{
		ID:         t.ID,
		Name:       t.Name,
		AccessCode: pgtype.Text{String: t.AccessCode, Valid: t.AccessCode != ""},
		CreatedAt:  t.CreatedAt,
		UpdatedAt:  t.UpdatedAt,
	}); err != nil {
		return fmt.Errorf("insert team: %w", err)
	}
	return nil
}

func (r *TeamRepo) FindTeamByID(ctx context.Context, teamID uuid.UUID) (teamdomain.Team, error) {
	q, err := inTx(ctx)
	if err != nil {
		return teamdomain.Team{}, err
	}
	row, err := q.GetTeamByID(ctx, teamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamdomain.Team{}, teamdomain.ErrTeamNotFound
		}
		return teamdomain.Team{}, fmt.Errorf("select team by id: %w", err)
	}
	return toDomainTeam(row), nil
}

func (r *TeamRepo) FindTeamByAccessCode(ctx context.Context, accessCode string) (teamdomain.Team, error) {
	q, err := inTx(ctx)
	if err != nil {
		return teamdomain.Team{}, err
	}
	row, err := q.GetTeamByAccessCode(ctx, pgtype.Text{String: accessCode, Valid: accessCode != ""})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamdomain.Team{}, teamdomain.ErrTeamNotFound
		}
		return teamdomain.Team{}, fmt.Errorf("select team by access code: %w", err)
	}
	return toDomainTeam(row), nil
}

func (r *TeamRepo) ListTeamsByUser(ctx context.Context, userID uuid.UUID) ([]teamdomain.TeamMembershipView, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListTeamsByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list teams by user: %w", err)
	}
	out := make([]teamdomain.TeamMembershipView, 0, len(rows))
	for _, row := range rows {
		role := teamdomain.Role(row.Role)
		code := ""
		if teamdomain.CanManageTeam(role) && row.AccessCode.Valid {
			code = row.AccessCode.String
		}
		out = append(out, teamdomain.TeamMembershipView{
			ID:         row.ID,
			Name:       row.Name,
			Role:       role,
			AccessCode: code,
			CreatedAt:  row.CreatedAt,
		})
	}
	return out, nil
}

func (r *TeamRepo) ListAllTeams(ctx context.Context, limit, offset int32) ([]teamdomain.Team, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListAllTeams(ctx, db.ListAllTeamsParams{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list all teams: %w", err)
	}
	out := make([]teamdomain.Team, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomainTeam(row))
	}
	return out, nil
}

func (r *TeamRepo) CountAllTeams(ctx context.Context) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	total, err := q.CountAllTeams(ctx)
	if err != nil {
		return 0, fmt.Errorf("count all teams: %w", err)
	}
	return total, nil
}

func (r *TeamRepo) ListTeamsByIDs(ctx context.Context, teamIDs []uuid.UUID) ([]teamdomain.Team, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(teamIDs) == 0 {
		return []teamdomain.Team{}, nil
	}
	rows, err := q.ListTeamsByIDs(ctx, teamIDs)
	if err != nil {
		return nil, fmt.Errorf("list teams by ids: %w", err)
	}
	out := make([]teamdomain.Team, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomainTeam(row))
	}
	return out, nil
}

func (r *TeamRepo) UpdateAccessCode(ctx context.Context, teamID uuid.UUID, accessCode string, updatedAt time.Time) (teamdomain.Team, error) {
	q, err := inTx(ctx)
	if err != nil {
		return teamdomain.Team{}, err
	}
	row, err := q.UpdateTeamAccessCode(ctx, db.UpdateTeamAccessCodeParams{
		ID:         teamID,
		AccessCode: pgtype.Text{String: accessCode, Valid: accessCode != ""},
		UpdatedAt:  updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamdomain.Team{}, teamdomain.ErrTeamNotFound
		}
		return teamdomain.Team{}, fmt.Errorf("update team access code: %w", err)
	}
	return toDomainTeam(row), nil
}

func (r *TeamRepo) DeleteTeam(ctx context.Context, teamID uuid.UUID) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.DeleteTeam(ctx, teamID); err != nil {
		return fmt.Errorf("delete team: %w", err)
	}
	return nil
}

func (r *TeamRepo) AddMember(ctx context.Context, m teamdomain.TeamMember) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.AddTeamMember(ctx, db.AddTeamMemberParams{
		ID:        m.ID,
		TeamID:    m.TeamID,
		UserID:    m.UserID,
		Role:      string(m.Role),
		CreatedAt: m.CreatedAt,
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return teamdomain.ErrMemberAlreadyExists
		}
		return fmt.Errorf("insert team member: %w", err)
	}
	return nil
}

func (r *TeamRepo) FindMember(ctx context.Context, teamID, userID uuid.UUID) (teamdomain.TeamMember, error) {
	q, err := inTx(ctx)
	if err != nil {
		return teamdomain.TeamMember{}, err
	}
	row, err := q.GetTeamMember(ctx, db.GetTeamMemberParams{
		TeamID: teamID,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamdomain.TeamMember{}, teamdomain.ErrMemberNotFound
		}
		return teamdomain.TeamMember{}, fmt.Errorf("select team member: %w", err)
	}
	return toDomainMember(row), nil
}

func (r *TeamRepo) ListMembers(ctx context.Context, teamID uuid.UUID) ([]teamdomain.TeamMember, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListTeamMembers(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("list team members: %w", err)
	}
	out := make([]teamdomain.TeamMember, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomainMember(row))
	}
	return out, nil
}

func (r *TeamRepo) ListMembersByTeamIDs(ctx context.Context, teamIDs []uuid.UUID) ([]teamdomain.TeamMember, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(teamIDs) == 0 {
		return []teamdomain.TeamMember{}, nil
	}
	rows, err := q.ListMembersByTeamIDs(ctx, teamIDs)
	if err != nil {
		return nil, fmt.Errorf("list members by team ids: %w", err)
	}
	out := make([]teamdomain.TeamMember, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDomainMember(row))
	}
	return out, nil
}

func (r *TeamRepo) UpdateMemberRole(ctx context.Context, teamID, userID uuid.UUID, role teamdomain.Role) (teamdomain.TeamMember, error) {
	q, err := inTx(ctx)
	if err != nil {
		return teamdomain.TeamMember{}, err
	}
	row, err := q.UpdateTeamMemberRole(ctx, db.UpdateTeamMemberRoleParams{
		TeamID: teamID,
		UserID: userID,
		Role:   string(role),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamdomain.TeamMember{}, teamdomain.ErrMemberNotFound
		}
		return teamdomain.TeamMember{}, fmt.Errorf("update team member role: %w", err)
	}
	return toDomainMember(row), nil
}

func (r *TeamRepo) RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	affected, err := q.RemoveTeamMember(ctx, db.RemoveTeamMemberParams{
		TeamID: teamID,
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("delete team member: %w", err)
	}
	if affected == 0 {
		return teamdomain.ErrMemberNotFound
	}
	return nil
}

func (r *TeamRepo) CountOwners(ctx context.Context, teamID uuid.UUID) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	count, err := q.CountTeamOwners(ctx, teamID)
	if err != nil {
		return 0, fmt.Errorf("count team owners: %w", err)
	}
	return count, nil
}

func toDomainTeam(row db.IamTeam) teamdomain.Team {
	code := ""
	if row.AccessCode.Valid {
		code = row.AccessCode.String
	}
	return teamdomain.Team{
		ID:         row.ID,
		Name:       row.Name,
		AccessCode: code,
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
	}
}

func toDomainMember(row db.IamTeamMember) teamdomain.TeamMember {
	return teamdomain.TeamMember{
		ID:        row.ID,
		TeamID:    row.TeamID,
		UserID:    row.UserID,
		Role:      teamdomain.Role(row.Role),
		CreatedAt: row.CreatedAt,
	}
}
