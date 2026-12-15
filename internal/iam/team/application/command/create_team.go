package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

type CreateTeamInput struct {
	ActorID uuid.UUID
	Name    string
}

// CreateTeam 在单事务内创建团队并将创建者绑定为初始 team-owner。
type CreateTeam struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
}

func NewCreateTeam(txMgr database.TransactionManager, teams teamdomain.Repository) *CreateTeam {
	return &CreateTeam{txMgr: txMgr, teams: teams}
}

func (uc *CreateTeam) Handle(ctx context.Context, input CreateTeamInput) (teamdomain.TeamMembershipView, error) {
	code, err := teamdomain.GenerateAccessCode()
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	now := time.Now().UTC()
	team, err := teamdomain.NewTeam(idgen.MustNewV7(), input.Name, code, now)
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}

	err = database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.teams.CreateTeam(txCtx, team); err != nil {
			return err
		}
		return uc.teams.AddMember(txCtx, teamdomain.TeamMember{
			ID:        idgen.MustNewV7(),
			TeamID:    team.ID,
			UserID:    input.ActorID,
			Role:      teamdomain.RoleOwner,
			CreatedAt: now,
		})
	})
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	return teamdomain.TeamMembershipView{
		ID:         team.ID,
		Name:       team.Name,
		Role:       teamdomain.RoleOwner,
		AccessCode: team.AccessCode,
		CreatedAt:  team.CreatedAt,
	}, nil
}
