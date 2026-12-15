package command

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	teamdomain "umami-go/internal/iam/team/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

type JoinTeamInput struct {
	ActorID    uuid.UUID
	AccessCode string
}

// JoinTeam 允许已登录用户凭团队邀请码加入指定团队，默认授予 team-member 角色。
type JoinTeam struct {
	txMgr database.TransactionManager
	teams teamdomain.Repository
}

func NewJoinTeam(txMgr database.TransactionManager, teams teamdomain.Repository) *JoinTeam {
	return &JoinTeam{txMgr: txMgr, teams: teams}
}

func (uc *JoinTeam) Handle(ctx context.Context, input JoinTeamInput) (teamdomain.TeamMembershipView, error) {
	code := strings.TrimSpace(input.AccessCode)
	if code == "" || len(code) > 64 {
		return teamdomain.TeamMembershipView{}, teamdomain.ErrInvalidAccessCode
	}
	now := time.Now().UTC()
	var out teamdomain.TeamMembershipView
	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		team, err := uc.teams.FindTeamByAccessCode(txCtx, code)
		if err != nil {
			return err
		}
		if err := uc.teams.AddMember(txCtx, teamdomain.TeamMember{
			ID:        idgen.MustNewV7(),
			TeamID:    team.ID,
			UserID:    input.ActorID,
			Role:      teamdomain.RoleMember,
			CreatedAt: now,
		}); err != nil {
			return err
		}
		out = teamdomain.TeamMembershipView{
			ID:        team.ID,
			Name:      team.Name,
			Role:      teamdomain.RoleMember,
			CreatedAt: team.CreatedAt,
		}
		return nil
	})
	if err != nil {
		return teamdomain.TeamMembershipView{}, err
	}
	return out, nil
}
