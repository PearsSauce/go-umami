package apikey

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	apikeycmd "umami-go/internal/iam/apikey/application/command"
	apikeyquery "umami-go/internal/iam/apikey/application/query"
	apikeydomain "umami-go/internal/iam/apikey/domain"
	apikeyrepo "umami-go/internal/iam/apikey/infrastructure/repository"
	apikeyhttp "umami-go/internal/iam/apikey/interfaces/http"
)

// Module 暴露 iam.apikey 座唯一装配出口（通则 §1.4）。
var Module = fx.Module("iam.apikey",
	fx.Provide(
		apikeyrepo.NewAPIKeyRepo,
		func(r *apikeyrepo.APIKeyRepo) apikeydomain.Repository { return r },
		apikeycmd.NewCreateAPIKey,
		apikeycmd.NewRevokeAPIKey,
		apikeyquery.NewListAPIKeys,
		apikeyquery.NewVerifyAPIKey,
		apikeyhttp.NewHandler,
	),
	fx.Invoke(func(e *echo.Echo, h *apikeyhttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
