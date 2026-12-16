package command

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/infrastructure/database"
)

type RotateAccessCodeInput struct {
	ActorID uuid.UUID
	TeamID  uuid.UUID
	AsAdmin bool
}

// RotateAccessCode 允许 team-owner、team-manager 或平台管理员重置团队邀请码，使旧邀请码立即失效。
type RotateAccessCode struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
}

func NewRotateAccessCode(txMgr database.TransactionManager, teams teamdomain.Repository) *RotateAccessCode {
	return &RotateAccessCode{txMgr: txMgr, teams: teams}
}

func (uc *RotateAccessCode) Handle(ctx context.Context, input RotateAccessCodeInput) (teamdomain.TeamMembershipView, error) {
	newCode, err := teamdomain.GenerateAccessCode()
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	now := time.Now().UTC()
	var out teamdomain.TeamMembershipView
	err = database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		var actorRole teamdomain.Role
		if input.AsAdmin {
			if _, err := uc.teams.FindTeamByID(txCtx, input.TeamID); err != nil {
				return err
			}
			if m, mErr := uc.teams.FindMember(txCtx, input.TeamID, input.ActorID); mErr == nil {
				actorRole = m.Role
			}
		} else {
			actor, err := uc.teams.FindMember(txCtx, input.TeamID, input.ActorID)
			if err != nil {
				if errors.Is(err, teamdomain.ErrMemberNotFound) {
					return teamdomain.ErrTeamForbidden
				}
				return err
			}
			if !teamdomain.CanManageTeam(actor.Role) {
				return teamdomain.ErrTeamForbidden
			}
			actorRole = actor.Role
		}
		team, err := uc.teams.UpdateAccessCode(txCtx, input.TeamID, newCode, now)
		if err != nil {
			return err
		}
		out = teamdomain.TeamMembershipView{
			ID:         team.ID,
			Name:       team.Name,
			Role:       actorRole,
			AccessCode: team.AccessCode,
			CreatedAt:  team.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	if input.AsAdmin {
		slog.Info("admin rotated team access code", "actor_id", input.ActorID, "team_id", input.TeamID)
	}
	return out, nil
}
