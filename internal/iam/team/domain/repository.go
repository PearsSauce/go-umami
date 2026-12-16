package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 iam.team 仓储契约，全部实现首行必须调用 inTx(ctx) 事务守卫。
type Repository interface {
	CreateTeam(ctx context.Context, team Team) error
	FindTeamByID(ctx context.Context, teamID uuid.UUID) (Team, error)
	FindTeamByAccessCode(ctx context.Context, accessCode string) (Team, error)
	ListTeamsByUser(ctx context.Context, userID uuid.UUID) ([]TeamMembershipView, error)
	ListAllTeams(ctx context.Context, limit, offset int32) ([]Team, error)
	CountAllTeams(ctx context.Context) (int64, error)
	ListTeamsByIDs(ctx context.Context, teamIDs []uuid.UUID) ([]Team, error)
	UpdateAccessCode(ctx context.Context, teamID uuid.UUID, accessCode string, updatedAt time.Time) (Team, error)
	DeleteTeam(ctx context.Context, teamID uuid.UUID) error

	AddMember(ctx context.Context, member TeamMember) error
	FindMember(ctx context.Context, teamID, userID uuid.UUID) (TeamMember, error)
	ListMembers(ctx context.Context, teamID uuid.UUID) ([]TeamMember, error)
	ListMembersByTeamIDs(ctx context.Context, teamIDs []uuid.UUID) ([]TeamMember, error)
	UpdateMemberRole(ctx context.Context, teamID, userID uuid.UUID, role Role) (TeamMember, error)
	RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error
	CountOwners(ctx context.Context, teamID uuid.UUID) (int64, error)
}
