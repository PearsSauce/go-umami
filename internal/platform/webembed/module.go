package webembed

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	webembedquery "umami-go/internal/platform/webembed/application/query"
	webembeddomain "umami-go/internal/platform/webembed/domain"
	webembedhttp "umami-go/internal/platform/webembed/interfaces/http"
)

// Module 装配 platform.webembed 座，为座内唯一允许引用 fx 的文件（通则 §1.4）。
var Module = fx.Module("platform.webembed",
	fx.Provide(
		webembedquery.NewResolveShareMeta,
		func(resolveShare *webembedquery.ResolveShareMeta, brandReader webembeddomain.SiteBrandReader) (*webembedhttp.Handler, error) {
			h, err := webembedhttp.NewHandler(resolveShare)
			if err != nil {
				return nil, err
			}
			return h.WithSiteBrandReader(brandReader), nil
		},
	),
	fx.Invoke(func(e *echo.Echo, h *webembedhttp.Handler) {
		h.RegisterRoutes(e)
	}),
)
