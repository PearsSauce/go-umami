package link

import (
	"go.uber.org/fx"

	linkcmd "umami-go/internal/workspace/link/application/command"
	linkquery "umami-go/internal/workspace/link/application/query"
	linkdomain "umami-go/internal/workspace/link/domain"
	linkrepo "umami-go/internal/workspace/link/infrastructure/repository"
	linkhttp "umami-go/internal/workspace/link/interfaces/http"
)

// Module 是 workspace.link 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("workspace.link",
	fx.Provide(
		linkrepo.NewLinkRepo,
		func(r *linkrepo.LinkRepo) linkdomain.Repository { return r },
		linkcmd.NewManageLinks,
		linkquery.NewListLinks,
		linkhttp.NewHandler,
	),
	fx.Invoke((*linkhttp.Handler).RegisterRoutes),
)
