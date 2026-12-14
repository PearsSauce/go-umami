package segment

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	segmentcmd "umami-go/internal/workspace/segment/application/command"
	segmentquery "umami-go/internal/workspace/segment/application/query"
	segmentdomain "umami-go/internal/workspace/segment/domain"
	segmentrepo "umami-go/internal/workspace/segment/infrastructure/repository"
	segmenthttp "umami-go/internal/workspace/segment/interfaces/http"
)

// Module 暴露 workspace.segment 座唯一装配出口（通则 §1.4）。
var Module = fx.Module("workspace.segment",
	fx.Provide(
		segmentrepo.NewSegmentRepo,
		func(r *segmentrepo.SegmentRepo) segmentdomain.Repository { return r },
		segmentcmd.NewManageSegments,
		segmentquery.NewListSegments,
		segmenthttp.NewHandler,
	),
	fx.Invoke(func(e *echo.Echo, h *segmenthttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
