package team

import (
	"go.uber.org/fx"

	teamdomain "umami-go/internal/iam/team/domain"
)

// Module 暴露 iam.team 座装配入口，并在启动期执行权限组目录自检。
var Module = fx.Module("iam.team",
	fx.Invoke(teamdomain.ValidateCatalogs),
)
