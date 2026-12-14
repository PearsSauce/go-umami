package query

import (
	"context"
	"errors"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/infrastructure/database"
)

// ListMyTeams 返回当前主体所属全部团队及其各自 RBAC 角色。
type ListMyTeams struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
}

func NewListMyTeams(txMgr database.TransactionManager, teams teamdomain.Repository) *ListMyTeams {
	return &ListMyTeams{txMgr: txMgr, teams: teams}
}

func (q *ListMyTeams) Handle(ctx context.Context, userID uuid.UUID) ([]teamdomain.TeamMembershipView, error) {
	var out []teamdomain.TeamMembershipView
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		items, err := q.teams.ListTeamsByUser(txCtx, userID)
		if err != nil {
			return err
		}
		out = items
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListTeamMembers 校验调用方为团队成员后，返回附带用户名的成员列表。
type ListTeamMembers struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
	users teamdomain.UserDirectoryReader
}

func NewListTeamMembers(txMgr database.TransactionManager, teams teamdomain.Repository, users teamdomain.UserDirectoryReader) *ListTeamMembers {
	return &ListTeamMembers{txMgr: txMgr, teams: teams, users: users}
}

func (q *ListTeamMembers) Handle(ctx context.Context, actorID, teamID uuid.UUID) ([]teamdomain.TeamMemberDetail, error) {
	var out []teamdomain.TeamMemberDetail
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		if _, err := q.teams.FindMember(txCtx, teamID, actorID); err != nil {
			if errors.Is(err, teamdomain.ErrMemberNotFound) {
				return teamdomain.ErrTeamForbidden
			}
			return err
		}
		members, err := q.teams.ListMembers(txCtx, teamID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(members))
		for _, m := range members {
			ids = append(ids, m.UserID)
		}
		usersMap, err := q.users.FindByIDs(txCtx, ids)
		if err != nil {
			return err
		}
		out = make([]teamdomain.TeamMemberDetail, 0, len(members))
		for _, m := range members {
			out = append(out, teamdomain.TeamMemberDetail{
				ID:        m.ID,
				TeamID:    m.TeamID,
				UserID:    m.UserID,
				Username:  usersMap[m.UserID].Username,
				Role:      m.Role,
				CreatedAt: m.CreatedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
