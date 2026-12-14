package command

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/infrastructure/database"
)

// LogoutInput 定义登出写用例入参。
type LogoutInput struct {
	SessionNo   string
	PrincipalID uuid.UUID
	ClientID    string
	Now         time.Time
}

// Logout 在单条事务内吊销当前会话，使后续三元归属验票立即失效。
type Logout struct {
	txMgr    database.TransactionManager
	sessions authndomain.SessionRepository
}

func NewLogout(txMgr database.TransactionManager, sessions authndomain.SessionRepository) *Logout {
	return &Logout{txMgr: txMgr, sessions: sessions}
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
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.sessions.RevokeSession(txCtx, in.SessionNo, in.PrincipalID, clientID, now)
	}); err != nil {
		return fmt.Errorf("logout revoke session: %w", err)
	}
	return nil
}
