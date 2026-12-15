package command

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

type AddMemberInput struct {
	ActorID  uuid.UUID
	TeamID   uuid.UUID
	Username string
	Role     string
}

type UpdateMemberRoleInput struct {
	ActorID      uuid.UUID
	TeamID       uuid.UUID
	TargetUserID uuid.UUID
	Role         string
}

type RemoveMemberInput struct {
	ActorID      uuid.UUID
	TeamID       uuid.UUID
	TargetUserID uuid.UUID
}

// ManageMembers 集中承载团队成员邀请、角色变更与移出/退出的 RBAC 事务用例。
type ManageMembers struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
	users teamdomain.UserDirectoryReader
}

func NewManageMembers(txMgr database.TransactionManager, teams teamdomain.Repository, users teamdomain.UserDirectoryReader) *ManageMembers {
	return &ManageMembers{txMgr: txMgr, teams: teams, users: users}
}

// AddByUsername 校验操作者权限与目标角色上界后，按用户名将成员加入团队。
func (uc *ManageMembers) AddByUsername(ctx context.Context, input AddMemberInput) (teamdomain.TeamMemberDetail, error) {
	role, err := teamdomain.ParseRole(input.Role)
	if err != nil {
		return teamdomain.TeamMemberDetail{}, err
	}
	username := strings.TrimSpace(input.Username)
	if username == "" {
		return teamdomain.TeamMemberDetail{}, teamdomain.ErrTargetUserNotFound
	}

	now := time.Now().UTC()
	var out teamdomain.TeamMemberDetail
	err = database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		actor, err := uc.teams.FindMember(txCtx, input.TeamID, input.ActorID)
		if err != nil {
			if errors.Is(err, teamdomain.ErrMemberNotFound) {
				return teamdomain.ErrTeamForbidden
			}
			return err
		}
		if !teamdomain.CanAssignRole(actor.Role, role) {
			return teamdomain.ErrTeamForbidden
		}
		targetUser, err := uc.users.FindByUsername(txCtx, username)
		if err != nil {
			return err
		}
		if targetUser.Disabled {
			return teamdomain.ErrTargetUserNotFound
		}
		member := teamdomain.TeamMember{
			ID:        idgen.MustNewV7(),
			TeamID:    input.TeamID,
			UserID:    targetUser.ID,
			Role:      role,
			CreatedAt: now,
		}
		if err := uc.teams.AddMember(txCtx, member); err != nil {
			return err
		}
		out = teamdomain.TeamMemberDetail{
			ID:        member.ID,
			TeamID:    member.TeamID,
			UserID:    member.UserID,
			Username:  targetUser.Username,
			Role:      member.Role,
			CreatedAt: member.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return teamdomain.TeamMemberDetail{}, err
	}
	return out, nil
}

// UpdateRole 调整成员角色，强制守卫越权提权与末位 team-owner 不可降级不变量。
func (uc *ManageMembers) UpdateRole(ctx context.Context, input UpdateMemberRoleInput) (teamdomain.TeamMemberDetail, error) {
	newRole, err := teamdomain.ParseRole(input.Role)
	if err != nil {
		return teamdomain.TeamMemberDetail{}, err
	}
	var out teamdomain.TeamMemberDetail
	err = database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		actor, err := uc.teams.FindMember(txCtx, input.TeamID, input.ActorID)
		if err != nil {
			if errors.Is(err, teamdomain.ErrMemberNotFound) {
				return teamdomain.ErrTeamForbidden
			}
			return err
		}
		if !teamdomain.CanAssignRole(actor.Role, newRole) {
			return teamdomain.ErrTeamForbidden
		}
		target, err := uc.teams.FindMember(txCtx, input.TeamID, input.TargetUserID)
		if err != nil {
			return err
		}
		if !teamdomain.CanModifyMember(actor.Role, target.Role) {
			return teamdomain.ErrTeamForbidden
		}
		if target.Role == teamdomain.RoleOwner && newRole != teamdomain.RoleOwner {
			owners, err := uc.teams.CountOwners(txCtx, input.TeamID)
			if err != nil {
				return err
			}
			if owners <= 1 {
				return teamdomain.ErrLastOwnerProtected
			}
		}
		updated, err := uc.teams.UpdateMemberRole(txCtx, input.TeamID, input.TargetUserID, newRole)
		if err != nil {
			return err
		}
		usersMap, err := uc.users.FindByIDs(txCtx, []uuid.UUID{updated.UserID})
		if err != nil {
			return err
		}
		out = teamdomain.TeamMemberDetail{
			ID:        updated.ID,
			TeamID:    updated.TeamID,
			UserID:    updated.UserID,
			Username:  usersMap[updated.UserID].Username,
			Role:      updated.Role,
			CreatedAt: updated.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return teamdomain.TeamMemberDetail{}, err
	}
	return out, nil
}

// Remove 允许成员主动退出或有权限的管理员移出成员，严守末位 team-owner 保护。
func (uc *ManageMembers) Remove(ctx context.Context, input RemoveMemberInput) error {
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		actor, err := uc.teams.FindMember(txCtx, input.TeamID, input.ActorID)
		if err != nil {
			if errors.Is(err, teamdomain.ErrMemberNotFound) {
				return teamdomain.ErrTeamForbidden
			}
			return err
		}
		target, err := uc.teams.FindMember(txCtx, input.TeamID, input.TargetUserID)
		if err != nil {
			return err
		}
		if input.ActorID != input.TargetUserID && !teamdomain.CanModifyMember(actor.Role, target.Role) {
			return teamdomain.ErrTeamForbidden
		}
		if target.Role == teamdomain.RoleOwner {
			owners, err := uc.teams.CountOwners(txCtx, input.TeamID)
			if err != nil {
				return err
			}
			if owners <= 1 {
				return teamdomain.ErrLastOwnerProtected
			}
		}
		return uc.teams.RemoveMember(txCtx, input.TeamID, input.TargetUserID)
	})
}
