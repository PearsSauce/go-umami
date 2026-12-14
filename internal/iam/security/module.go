package security

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	sechttp "umami-go/internal/iam/security/interfaces/http"
)

// Module 暴露 iam.security 座装配入口，并将认证面限流中间件挂入 Echo 链路。
var Module = fx.Module("iam.security",
	fx.Provide(func() *sechttp.AuthThrottle {
		return sechttp.NewAuthThrottle(10, 20.0/60.0)
	}),
	fx.Invoke(func(e *echo.Echo, throttle *sechttp.AuthThrottle) {
		e.Use(throttle.Middleware())
	}),
)
