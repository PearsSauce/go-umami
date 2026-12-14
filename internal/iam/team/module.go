package team

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	teamcmd "umami-go/internal/iam/team/application/command"
	teamquery "umami-go/internal/iam/team/application/query"
	teamdomain "umami-go/internal/iam/team/domain"
	teamrepo "umami-go/internal/iam/team/infrastructure/repository"
	teamhttp "umami-go/internal/iam/team/interfaces/http"
)

// Module 暴露 iam.team 座装配入口（座内唯一允许出现 fx. 的文件），并在启动期校验权限目录。
var Module = fx.Module("iam.team",
	fx.Provide(
		teamrepo.NewTeamRepo,
		func(r *teamrepo.TeamRepo) teamdomain.Repository { return r },
		teamcmd.NewCreateTeam,
		teamcmd.NewJoinTeam,
		teamcmd.NewManageMembers,
		teamcmd.NewRotateAccessCode,
		teamquery.NewListMyTeams,
		teamquery.NewListTeamMembers,
		teamhttp.NewHandler,
	),
	fx.Invoke(teamdomain.ValidateCatalogs),
	fx.Invoke(func(e *echo.Echo, h *teamhttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
