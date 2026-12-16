package query

import (
	"context"
	"errors"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/infrastructure/database"
)

// AdminListTeamsResult 返回平台管理面全站团队台账与总数。
type AdminListTeamsResult struct {
	Items []teamdomain.TeamAdminView `json:"items"`
	Total int64                      `json:"total"`
}

// ListMyTeams 返回当前主体所属全部团队及其各自 RBAC 角色，同时支撑管理面全站团队聚合视图。
type ListMyTeams struct {
	txMgr    database.TransactionManager
	teams    teamdomain.Repository
	users    teamdomain.UserDirectoryReader
	websites teamdomain.TeamWebsitePort
}

func NewListMyTeams(txMgr database.TransactionManager, teams teamdomain.Repository) *ListMyTeams {
	return &ListMyTeams{txMgr: txMgr, teams: teams}
}

func (q *ListMyTeams) WithAdminPorts(users teamdomain.UserDirectoryReader, websites teamdomain.TeamWebsitePort) *ListMyTeams {
	q.users = users
	q.websites = websites
	return q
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

// HandleAdminAll 返回全站所有团队台账（含所有者、成员数、托管站点数及管理员自身加入状态）。
func (q *ListMyTeams) HandleAdminAll(ctx context.Context, actorID uuid.UUID, limit, offset int32) (AdminListTeamsResult, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	var out AdminListTeamsResult
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		total, err := q.teams.CountAllTeams(txCtx)
		if err != nil {
			return err
		}
		teams, err := q.teams.ListAllTeams(txCtx, limit, offset)
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			out = AdminListTeamsResult{Items: []teamdomain.TeamAdminView{}, Total: total}
			return nil
		}
		teamIDs := make([]uuid.UUID, 0, len(teams))
		for _, t := range teams {
			teamIDs = append(teamIDs, t.ID)
		}
		members, err := q.teams.ListMembersByTeamIDs(txCtx, teamIDs)
		if err != nil {
			return err
		}
		memberCounts := make(map[uuid.UUID]int64, len(teams))
		ownerByTeam := make(map[uuid.UUID]uuid.UUID, len(teams))
		myRoleByTeam := make(map[uuid.UUID]teamdomain.Role)
		ownerIDSet := make(map[uuid.UUID]struct{})
		ownerIDs := make([]uuid.UUID, 0, len(teams))
		for _, m := range members {
			memberCounts[m.TeamID]++
			if m.UserID == actorID {
				myRoleByTeam[m.TeamID] = m.Role
			}
			if m.Role == teamdomain.RoleOwner {
				if _, already := ownerByTeam[m.TeamID]; !already {
					ownerByTeam[m.TeamID] = m.UserID
					if _, seen := ownerIDSet[m.UserID]; !seen {
						ownerIDSet[m.UserID] = struct{}{}
						ownerIDs = append(ownerIDs, m.UserID)
					}
				}
			}
		}
		var ownersMap map[uuid.UUID]teamdomain.UserSummary
		if q.users != nil && len(ownerIDs) > 0 {
			ownersMap, err = q.users.FindByIDs(txCtx, ownerIDs)
			if err != nil {
				return err
			}
		}
		var siteCounts map[uuid.UUID]int64
		if q.websites != nil {
			siteCounts, err = q.websites.CountByTeamIDs(txCtx, teamIDs)
			if err != nil {
				return err
			}
		}
		views := make([]teamdomain.TeamAdminView, 0, len(teams))
		for _, t := range teams {
			myRole, isMember := myRoleByTeam[t.ID]
			ownerID := ownerByTeam[t.ID]
			owner := ownersMap[ownerID]
			views = append(views, teamdomain.TeamAdminView{
				ID:               t.ID,
				Name:             t.Name,
				AccessCode:       t.AccessCode,
				OwnerUserID:      ownerID,
				OwnerUsername:    owner.Username,
				OwnerDisplayName: owner.DisplayName,
				MemberCount:      memberCounts[t.ID],
				WebsiteCount:     siteCounts[t.ID],
				MyRole:           myRole,
				IsMember:         isMember,
				CreatedAt:        t.CreatedAt,
			})
		}
		out = AdminListTeamsResult{Items: views, Total: total}
		return nil
	})
	if err != nil {
		return AdminListTeamsResult{}, err
	}
	return out, nil
}

// ListTeamMembers 校验调用方为团队成员（或平台管理面）后，返回附带用户名的成员列表与团队托管站点。
type ListTeamMembers struct {
	txMgr    database.TransactionManager
	teams    teamdomain.Repository
	users    teamdomain.UserDirectoryReader
	websites teamdomain.TeamWebsitePort
}

func NewListTeamMembers(txMgr database.TransactionManager, teams teamdomain.Repository, users teamdomain.UserDirectoryReader) *ListTeamMembers {
	return &ListTeamMembers{txMgr: txMgr, teams: teams, users: users}
}

func (q *ListTeamMembers) WithWebsites(websites teamdomain.TeamWebsitePort) *ListTeamMembers {
	q.websites = websites
	return q
}

func (q *ListTeamMembers) Handle(ctx context.Context, actorID, teamID uuid.UUID) ([]teamdomain.TeamMemberDetail, error) {
	return q.handleMembers(ctx, actorID, teamID, false)
}

func (q *ListTeamMembers) HandleAdmin(ctx context.Context, teamID uuid.UUID) ([]teamdomain.TeamMemberDetail, error) {
	return q.handleMembers(ctx, uuid.Nil, teamID, true)
}

func (q *ListTeamMembers) handleMembers(ctx context.Context, actorID, teamID uuid.UUID, asAdmin bool) ([]teamdomain.TeamMemberDetail, error) {
	var out []teamdomain.TeamMemberDetail
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		if asAdmin {
			if _, err := q.teams.FindTeamByID(txCtx, teamID); err != nil {
				return err
			}
		} else {
			if _, err := q.teams.FindMember(txCtx, teamID, actorID); err != nil {
				if errors.Is(err, teamdomain.ErrMemberNotFound) {
					return teamdomain.ErrTeamForbidden
				}
				return err
			}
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
			u := usersMap[m.UserID]
			detail := teamdomain.TeamMemberDetail{
				ID:          m.ID,
				TeamID:      m.TeamID,
				UserID:      m.UserID,
				Username:    u.Username,
				DisplayName: u.DisplayName,
				Role:        m.Role,
				CreatedAt:   m.CreatedAt,
			}
			if asAdmin {
				detail.Email = u.Email
			}
			out = append(out, detail)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// HandleWebsites 返回指定团队下托管的全部站点摘要（客户面校验成员身份，管理面放行）。
func (q *ListTeamMembers) HandleWebsites(ctx context.Context, actorID, teamID uuid.UUID, asAdmin bool) ([]teamdomain.TeamWebsiteItem, error) {
	var out []teamdomain.TeamWebsiteItem
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		if asAdmin {
			if _, err := q.teams.FindTeamByID(txCtx, teamID); err != nil {
				return err
			}
		} else {
			if _, err := q.teams.FindMember(txCtx, teamID, actorID); err != nil {
				if errors.Is(err, teamdomain.ErrMemberNotFound) {
					return teamdomain.ErrTeamForbidden
				}
				return err
			}
		}
		if q.websites == nil {
			out = []teamdomain.TeamWebsiteItem{}
			return nil
		}
		items, err := q.websites.ListByTeam(txCtx, teamID)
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
