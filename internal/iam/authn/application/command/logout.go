package command

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/internal/iam/authn/infrastructure/oidc"
	"umami-go/shared/infrastructure/database"
)

// LogoutInput 定义登出写用例入参。
type LogoutInput struct {
	SessionNo   string
	PrincipalID uuid.UUID
	ClientID    string
	Now         time.Time
}

// Logout 在单条事务内吊销当前会话，使后续三元归属验票立即失效；
// 若会话关联上游 OIDC refresh_token，则在主事务提交后于事务外联动吊销上游会话（规范 §4.4）。
type Logout struct {
	txMgr      database.TransactionManager
	sessions   authndomain.SessionRepository
	oidcRepo   authndomain.OIDCRepository
	oidcClient *oidc.Client
	cipher     *oidc.FieldCipher
}

func NewLogout(txMgr database.TransactionManager, sessions authndomain.SessionRepository) *Logout {
	return &Logout{txMgr: txMgr, sessions: sessions}
}

// WithOIDCRevocation 注入上游 OIDC 令牌吊销依赖；未启用 SSO 时可不注入。
func (uc *Logout) WithOIDCRevocation(repo authndomain.OIDCRepository, client *oidc.Client, cipher *oidc.FieldCipher) *Logout {
	uc.oidcRepo = repo
	uc.oidcClient = client
	uc.cipher = cipher
	return uc
}

func (uc *Logout) Handle(ctx context.Context, in LogoutInput) error {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		clientID = defaultClientID
	}

	var extMeta authndomain.ExternalSessionMeta
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if uc.oidcRepo != nil {
			var err error
			extMeta, err = uc.oidcRepo.RevokeSessionReturningExternal(txCtx, in.SessionNo, in.PrincipalID, clientID, now)
			return err
		}
		return uc.sessions.RevokeSession(txCtx, in.SessionNo, in.PrincipalID, clientID, now)
	}); err != nil {
		return fmt.Errorf("logout revoke session: %w", err)
	}

	// 上游 HTTP /revoke 严格放在数据库事务提交之后，避免外部抖动拖死连接池或阻断本地登出。
	if extMeta.ExternalRefreshEnc != "" && uc.oidcClient != nil && uc.oidcClient.Enabled() && uc.cipher != nil {
		plainRefresh, err := uc.cipher.Decrypt(extMeta.ExternalRefreshEnc)
		if err != nil {
			slog.Warn("decrypt upstream refresh token during logout failed", "error", err)
			return nil
		}
		if plainRefresh != "" {
			rCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if rErr := uc.oidcClient.RevokeToken(rCtx, plainRefresh); rErr != nil {
				slog.Warn("oidc upstream session revoke failed during logout", "error", rErr)
			}
			cancel()
		}
	}
	return nil
}
