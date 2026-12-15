package website

import (
	"go.uber.org/fx"

	websitecmd "umami-go/internal/workspace/website/application/command"
	websitequery "umami-go/internal/workspace/website/application/query"
	websitedomain "umami-go/internal/workspace/website/domain"
	websiterepo "umami-go/internal/workspace/website/infrastructure/repository"
	websitehttp "umami-go/internal/workspace/website/interfaces/http"
)

// Module 暴露 workspace.website 座唯一装配出口（规范 §2.3）。
var Module = fx.Module("workspace.website",
	fx.Provide(
		websiterepo.NewWebsiteRepo,
		func(r *websiterepo.WebsiteRepo) websitedomain.Repository { return r },
		websitecmd.NewCreateWebsite,
		websitecmd.NewUpdateWebsite,
		websitecmd.NewDeleteWebsite,
		websitecmd.NewUpdateShare,
		websitecmd.NewAssignTeam,
		websitequery.NewListWebsites,
		websitehttp.NewHandler,
	),
	fx.Invoke((*websitehttp.Handler).RegisterRoutes),
)
