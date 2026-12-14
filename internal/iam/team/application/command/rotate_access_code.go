package command

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/infrastructure/database"
)

type RotateAccessCodeInput struct {
	ActorID uuid.UUID
	TeamID  uuid.UUID
}

// RotateAccessCode 允许 team-owner 或 team-manager 重置团队邀请码，使旧邀请码立即失效。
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
		team, err := uc.teams.UpdateAccessCode(txCtx, input.TeamID, newCode, now)
		if err != nil {
			return err
		}
		out = teamdomain.TeamMembershipView{
			ID:         team.ID,
			Name:       team.Name,
			Role:       actor.Role,
			AccessCode: team.AccessCode,
			CreatedAt:  team.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	return out, nil
}
