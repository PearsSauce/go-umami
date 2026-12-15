package report

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	reportquery "umami-go/internal/analytics/report/application/query"
	reportdomain "umami-go/internal/analytics/report/domain"
	reportrepo "umami-go/internal/analytics/report/infrastructure/repository"
	reporthttp "umami-go/internal/analytics/report/interfaces/http"
)

// Module 装配 analytics.report 座，为座内唯一允许出现 fx. 的文件（通则 §1.4）。
var Module = fx.Module("analytics.report",
	fx.Provide(
		reportrepo.NewReportRepo,
		func(r *reportrepo.ReportRepo) reportdomain.Repository { return r },
		reportquery.NewRunFunnel,
		reportquery.NewRunRetention,
		reportquery.NewRunAttribution,
		reportquery.NewRunGoals,
		reportquery.NewRunJourney,
		func(
			funnel *reportquery.RunFunnel,
			retention *reportquery.RunRetention,
			attribution *reportquery.RunAttribution,
			goals *reportquery.RunGoals,
			journey *reportquery.RunJourney,
			authMW echo.MiddlewareFunc,
		) *reporthttp.Handler {
			return reporthttp.NewHandler(funnel, retention, attribution, authMW).
				WithGoalsAndJourney(goals, journey)
		},
	),
	fx.Invoke(func(e *echo.Echo, h *reporthttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
