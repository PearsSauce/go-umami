package authn

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	authncmd "umami-go/internal/iam/authn/application/command"
	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	"umami-go/internal/iam/authn/infrastructure/oidc"
	authnrepo "umami-go/internal/iam/authn/infrastructure/repository"
	authnhttp "umami-go/internal/iam/authn/interfaces/http"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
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
		func(r *authnrepo.SessionRepo) authndomain.OIDCRepository { return r },
		func(r *authnrepo.SessionRepo) authndomain.AuthAuditRepository { return r },
		func(env config.EnvConfig) (*oidc.FieldCipher, error) {
			return oidc.NewFieldCipher(env.FieldEncryptionKey)
		},
		func(env config.EnvConfig) (*oidc.Client, error) {
			return oidc.NewClient(oidc.Config{
				Enabled:      env.TqqSSOEnabled,
				DisplayName:  env.TqqSSODisplayName,
				Issuer:       env.TqqSSOIssuer,
				ClientID:     env.TqqSSOClientID,
				ClientSecret: env.TqqSSOClientSecret,
				RedirectURI:  env.TqqSSORedirectURI,
				Scopes:       env.TqqSSOScopes,
			})
		},
		authncrypto.NewVerifier,
		authncmd.NewLogin,
		authncmd.NewRegister,
		authncmd.NewRefresh,
		func(
			txMgr database.TransactionManager,
			sessions authndomain.SessionRepository,
			oidcRepo authndomain.OIDCRepository,
			client *oidc.Client,
			cipher *oidc.FieldCipher,
		) *authncmd.Logout {
			return authncmd.NewLogout(txMgr, sessions).WithOIDCRevocation(oidcRepo, client, cipher)
		},
		func(
			txMgr database.TransactionManager,
			oidcRepo authndomain.OIDCRepository,
			audits authndomain.AuthAuditRepository,
			provisioner authndomain.OIDCUserProvisioner,
			signer authndomain.TokenSigner,
			regPolicy authndomain.RegistrationPolicyReader,
			oidcPolicy authndomain.OIDCPolicyReader,
			client *oidc.Client,
			cipher *oidc.FieldCipher,
			env config.EnvConfig,
		) *authncmd.OIDCAuth {
			return authncmd.NewOIDCAuth(
				txMgr,
				oidcRepo,
				audits,
				provisioner,
				signer,
				regPolicy,
				client,
				cipher,
				authncmd.OIDCAuthConfig{
					DemoMode:          env.IsDev(),
					LocalLoginEnabled: env.EffectiveLocalLoginEnabled(),
					AutoProvision:     env.TqqSSOAutoProvision,
					AdminEmails:       env.TqqSSOAdminEmails,
					AdminSubjects:     env.TqqSSOAdminSubjects,
				},
			).WithOIDCPolicy(oidcPolicy)
		},
		func(
			login *authncmd.Login,
			register *authncmd.Register,
			refresh *authncmd.Refresh,
			logout *authncmd.Logout,
			oidcUC *authncmd.OIDCAuth,
			authMW echo.MiddlewareFunc,
		) *authnhttp.Handler {
			return authnhttp.NewHandler(login, refresh, logout, authMW).
				WithRegister(register).
				WithOIDC(oidcUC)
		},
	),
	fx.Invoke((*authnhttp.Handler).RegisterRoutes),
)
