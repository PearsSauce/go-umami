package authn

import (
	"go.uber.org/fx"

	authncmd "umami-go/internal/iam/authn/application/command"
	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
)

// Module 暴露 iam.authn 座唯一装配入口（规范 §2.3）。
var Module = fx.Module("iam.authn",
	fx.Provide(
		authncrypto.NewArgon2idHasher,
		func(h *authncrypto.Argon2idHasher) authndomain.PasswordHasher { return h },
		func() (*authncrypto.ES256Signer, error) {
			return authncrypto.NewEphemeralES256Signer("default-k1")
		},
		func(s *authncrypto.ES256Signer) authndomain.TokenSigner { return s },
		authnrepo.NewSessionRepo,
		func(r *authnrepo.SessionRepo) authndomain.SessionRepository { return r },
		func(r *authnrepo.SessionRepo) authndomain.AuthAuditRepository { return r },
		authncrypto.NewVerifier,
		authncmd.NewLogin,
		authncmd.NewRefresh,
		authncmd.NewLogout,
		authnhttp.NewHandler,
	),
	fx.Invoke((*authnhttp.Handler).RegisterRoutes),
)
