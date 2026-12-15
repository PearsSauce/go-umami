package user

import (
	"go.uber.org/fx"

	usercmd "umami-go/internal/iam/user/application/command"
	userquery "umami-go/internal/iam/user/application/query"
	userdomain "umami-go/internal/iam/user/domain"
	userrepo "umami-go/internal/iam/user/infrastructure/repository"
	userhttp "umami-go/internal/iam/user/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// Module 暴露 iam.user 座装配入口；座内仅本文件允许出现 fx. 标记（规范 §2.3）。
var Module = fx.Module("iam.user",
	fx.Provide(
		userrepo.NewUserRepo,
		func(r *userrepo.UserRepo) userdomain.Repository { return r },
		func(
			txMgr database.TransactionManager,
			repo userdomain.Repository,
			hasher userdomain.PasswordHasher,
			sessions userdomain.SessionRevoker,
			env config.EnvConfig,
		) *usercmd.ManageUsers {
			return usercmd.NewManageUsers(txMgr, repo, hasher, sessions).
				WithLocalLoginPolicy(env.EffectiveLocalLoginEnabled)
		},
		userquery.NewQueryUsers,
		userhttp.NewHandler,
	),
	fx.Invoke((*userhttp.Handler).RegisterRoutes),
)
