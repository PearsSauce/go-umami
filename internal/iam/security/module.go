package security

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	seccmd "umami-go/internal/iam/security/application/command"
	secquery "umami-go/internal/iam/security/application/query"
	secdomain "umami-go/internal/iam/security/domain"
	seccrypto "umami-go/internal/iam/security/infrastructure/crypto"
	secrepo "umami-go/internal/iam/security/infrastructure/repository"
	sechttp "umami-go/internal/iam/security/interfaces/http"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/config"
)

// Module 暴露 iam.security 座装配入口，挂载认证面限流中间件并注册 2FA 与 Step-Up 路由（规范 §2.3）。
var Module = fx.Module("iam.security",
	fx.Provide(
		func(cacheStore cache.Store) *sechttp.AuthThrottle {
			return sechttp.NewAuthThrottle(10, 20.0/60.0).WithCacheStore(cacheStore)
		},
		secrepo.NewSecurityRepo,
		func(r *secrepo.SecurityRepo) secdomain.Repository { return r },
		func(r *secrepo.SecurityRepo) secdomain.SecurityPurger { return r },
		func(env config.EnvConfig) (*seccrypto.TOTPAndFieldCipher, error) {
			return seccrypto.NewTOTPAndFieldCipher(env.FieldEncryptionKey)
		},
		func(c *seccrypto.TOTPAndFieldCipher) secdomain.TOTPProvider { return c },
		seccmd.NewManage2FA,
		secquery.NewSecurityStatusQuery,
		sechttp.NewHandler,
	),
	fx.Invoke(func(e *echo.Echo, throttle *sechttp.AuthThrottle, h *sechttp.Handler) {
		e.Use(throttle.Middleware())
		h.RegisterRoutes(e)
	}),
)
