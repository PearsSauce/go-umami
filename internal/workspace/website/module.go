package website

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
	"umami-go/shared/infrastructure/database"
)

// Module 暴露 workspace.website 座唯一装配出口（规范 §2.3）。
var Module = fx.Module("workspace.website",
	fx.Provide(
		websiterepo.NewWebsiteRepo,
		func(r *websiterepo.WebsiteRepo) websitedomain.Repository { return r },
		websitecmd.NewCreateWebsite,
		func(
			txMgr database.TransactionManager,
			repo websitedomain.Repository,
			teamPerm websitedomain.TeamPermissionReader,
			inv websitedomain.WebsiteCacheInvalidator,
		) *websitecmd.UpdateWebsite {
			return websitecmd.NewUpdateWebsite(txMgr, repo, teamPerm).WithCacheInvalidator(inv)
		},
		func(
			txMgr database.TransactionManager,
			repo websitedomain.Repository,
			teamPerm websitedomain.TeamPermissionReader,
			inv websitedomain.WebsiteCacheInvalidator,
		) *websitecmd.DeleteWebsite {
			return websitecmd.NewDeleteWebsite(txMgr, repo, teamPerm).WithCacheInvalidator(inv)
		},
		func(
			txMgr database.TransactionManager,
			repo websitedomain.Repository,
			teamPerm websitedomain.TeamPermissionReader,
			purger websitedomain.WebsiteDataPurger,
			inv websitedomain.WebsiteCacheInvalidator,
		) *websitecmd.ResetWebsite {
			return websitecmd.NewResetWebsite(txMgr, repo, teamPerm, purger).WithCacheInvalidator(inv)
		},
		func(
			txMgr database.TransactionManager,
			repo websitedomain.Repository,
			teamPerm websitedomain.TeamPermissionReader,
			inv websitedomain.WebsiteCacheInvalidator,
		) *websitecmd.UpdateShare {
			return websitecmd.NewUpdateShare(txMgr, repo, teamPerm).WithCacheInvalidator(inv)
		},
		websitecmd.NewAssignTeam,
		websitequery.NewListWebsites,
		func(
			create *websitecmd.CreateWebsite,
			update *websitecmd.UpdateWebsite,
			remove *websitecmd.DeleteWebsite,
			reset *websitecmd.ResetWebsite,
			updateShare *websitecmd.UpdateShare,
			assignTeam *websitecmd.AssignTeam,
			list *websitequery.ListWebsites,
			authMW echo.MiddlewareFunc,
		) *websitehttp.Handler {
			return websitehttp.NewHandler(create, update, remove, updateShare, assignTeam, list, authMW).WithReset(reset)
		},
	),
	fx.Invoke((*websitehttp.Handler).RegisterRoutes),
)
