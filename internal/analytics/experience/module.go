package experience

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	expcmd "umami-go/internal/analytics/experience/application/command"
	expquery "umami-go/internal/analytics/experience/application/query"
	expdomain "umami-go/internal/analytics/experience/domain"
	exprepo "umami-go/internal/analytics/experience/infrastructure/repository"
	exphttp "umami-go/internal/analytics/experience/interfaces/http"
)

// Module 暴露 analytics.experience 座唯一装配出口（通则 §1.4）。
var Module = fx.Module("analytics.experience",
	fx.Provide(
		exprepo.NewExperienceRepo,
		func(r *exprepo.ExperienceRepo) expdomain.Repository { return r },
		expquery.NewGetExperience,
		expcmd.NewUpdateErrorIssue,
		exphttp.NewHandler,
	),
	fx.Invoke(func(e *echo.Echo, h *exphttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
