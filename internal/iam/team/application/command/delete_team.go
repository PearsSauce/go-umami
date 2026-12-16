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

// DeleteTeamInput 为解散团队写用例入参。
type DeleteTeamInput struct {
	ActorID uuid.UUID
	TeamID  uuid.UUID
	AsAdmin bool
}

// DeleteTeamResult 返回解散结果与回退至个人名下的站点数。
type DeleteTeamResult struct {
	OK               bool  `json:"ok"`
	DetachedWebsites int64 `json:"detached_websites"`
}

// DeleteTeam 在单事务内校验团队所有者或平台管理员权限，先将团队内全部站点解绑回各自创建者个人空间（不删除统计数据），
// 再删除团队及其成员关系（规范 §4.3）。
type DeleteTeam struct {
	txMgr    database.TransactionManager
	teams    teamdomain.Repository
	websites teamdomain.TeamWebsitePort
}

func NewDeleteTeam(
	txMgr database.TransactionManager,
	teams teamdomain.Repository,
	websites teamdomain.TeamWebsitePort,
) *DeleteTeam {
	return &DeleteTeam{txMgr: txMgr, teams: teams, websites: websites}
}

func (uc *DeleteTeam) Handle(ctx context.Context, in DeleteTeamInput) (DeleteTeamResult, error) {
	now := time.Now().UTC()
	var (
		teamName string
		detached int64
	)
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		team, err := uc.teams.FindTeamByID(txCtx, in.TeamID)
		if err != nil {
			return err
		}
		teamName = team.Name
		if !in.AsAdmin {
			actor, err := uc.teams.FindMember(txCtx, in.TeamID, in.ActorID)
			if err != nil {
				if errors.Is(err, teamdomain.ErrMemberNotFound) {
					return teamdomain.ErrTeamForbidden
				}
				return err
			}
			if actor.Role != teamdomain.RoleOwner {
				return teamdomain.ErrTeamForbidden
			}
		}
		if uc.websites != nil {
			n, err := uc.websites.DetachTeam(txCtx, in.TeamID, now)
			if err != nil {
				return err
			}
			detached = n
		}
		return uc.teams.DeleteTeam(txCtx, in.TeamID)
	}); err != nil {
		return DeleteTeamResult{}, err
	}

	slog.Info("team dissolved",
		"actor_id", in.ActorID,
		"as_admin", in.AsAdmin,
		"team_id", in.TeamID,
		"team_name", teamName,
		"detached_websites", detached,
	)
	return DeleteTeamResult{
		OK:               true,
		DetachedWebsites: detached,
	}, nil
}
