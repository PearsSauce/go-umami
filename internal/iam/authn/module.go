package authn

import (
	"go.uber.org/fx"

	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
)

// Module 暴露 iam.authn 座装配入口。
var Module = fx.Module("iam.authn",
	fx.Provide(
		authncrypto.NewArgon2idHasher,
		func(h *authncrypto.Argon2idHasher) authndomain.PasswordHasher { return h },
	),
)
