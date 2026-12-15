package command

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

var errRefreshReplaySignal = errors.New("authn: internal refresh replay signal")

// RefreshInput 定义续签写用例入参。
type RefreshInput struct {
	SessionNo    string
	PrincipalID  uuid.UUID
	ClientID     string
	Role         string
	RefreshToken string
	MaskedIP     string
	UserAgent    string
	Now          time.Time
}

// Refresh 实现原子 CAS 续签与重放全会话撤销（通则 §3.5、§8.2；规范 §4.4、§9.1）。
// 检测到旧 refresh 令牌重放时，主事务回滚后在事务外撤销该主体全部活跃会话并记审计账。
type Refresh struct {
	txMgr    database.TransactionManager
	sessions authndomain.SessionRepository
	audits   authndomain.AuthAuditRepository
	signer   authndomain.TokenSigner
}

func NewRefresh(
	txMgr database.TransactionManager,
	sessions authndomain.SessionRepository,
	audits authndomain.AuthAuditRepository,
	signer authndomain.TokenSigner,
) *Refresh {
	return &Refresh{
		txMgr:    txMgr,
		sessions: sessions,
		audits:   audits,
		signer:   signer,
	}
}

func (uc *Refresh) Handle(ctx context.Context, in RefreshInput) (LoginOutput, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		clientID = defaultClientID
	}
	if strings.TrimSpace(in.SessionNo) == "" || in.PrincipalID == uuid.Nil || strings.TrimSpace(in.RefreshToken) == "" {
		return LoginOutput{}, authndomain.ErrInvalidToken
	}

	providedHash := uc.signer.HashRefreshToken(in.RefreshToken)
	var out LoginOutput

	err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		state, findErr := uc.sessions.GetSessionForRefresh(txCtx, in.SessionNo, in.PrincipalID, clientID)
		if findErr != nil {
			if errors.Is(findErr, authndomain.ErrSessionNotFound) {
				return authndomain.ErrInvalidToken
			}
			return fmt.Errorf("load session for refresh: %w", findErr)
		}
		if state.Revoked || !state.ExpiresAt.After(now) {
			return authndomain.ErrInvalidToken
		}
		if subtle.ConstantTimeCompare([]byte(state.RefreshHash), []byte(providedHash)) != 1 {
			return errRefreshReplaySignal
		}

		nextPlain, nextHash, genErr := uc.signer.GenerateRefreshToken()
		if genErr != nil {
			return genErr
		}
		swapped, casErr := uc.sessions.RotateRefreshCAS(txCtx, in.SessionNo, in.PrincipalID, clientID, providedHash, nextHash, now)
		if casErr != nil {
			return fmt.Errorf("rotate refresh cas: %w", casErr)
		}
		if !swapped {
			// 并发竞态下旧摘要已被另一路换走，按重放处置。
			return errRefreshReplaySignal
		}

		accessExp := now.Add(accessTokenTTL)
		accessToken, signErr := uc.signer.SignAccessToken(authndomain.TokenClaims{
			SessionNo:   in.SessionNo,
			PrincipalID: in.PrincipalID,
			ClientID:    clientID,
			Role:        in.Role,
			IssuedAt:    now.Unix(),
			ExpiresAt:   accessExp.Unix(),
		})
		if signErr != nil {
			return fmt.Errorf("sign refreshed access token: %w", signErr)
		}

		out = LoginOutput{
			AccessToken:  accessToken,
			RefreshToken: nextPlain,
			SessionNo:    in.SessionNo,
			PrincipalID:  in.PrincipalID,
			Role:         in.Role,
			ExpiresAt:    accessExp,
		}
		return nil
	})

	if errors.Is(err, errRefreshReplaySignal) {
		uc.purgeReplayedSessionOutsideTx(ctx, in.PrincipalID, in.SessionNo, in.MaskedIP, in.UserAgent, now)
		return LoginOutput{}, authndomain.ErrRefreshReplay
	}
	if err != nil {
		return LoginOutput{}, err
	}
	return out, nil
}

// purgeReplayedSessionOutsideTx 在主事务外撤销该主体全部会话并记录重放审计，防止随主事务回滚消失。
func (uc *Refresh) purgeReplayedSessionOutsideTx(ctx context.Context, principalID uuid.UUID, sessionNo, maskedIP, ua string, now time.Time) {
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.sessions.RevokeAllByPrincipal(txCtx, principalID, now); err != nil {
			return err
		}
		if uc.audits != nil {
			uid := principalID
			return uc.audits.RecordAttempt(txCtx, authndomain.AuthAuditRecord{
				ID:             idgen.MustNewV7(),
				PrincipalID:    &uid,
				IdentifierHash: hashIdentifier(sessionNo),
				Action:         "replay_detected",
				Outcome:        "revoked",
				Reason:         "refresh_token_replay",
				MaskedIP:       maskedIP,
				UserAgent:      truncateUA(ua),
				CreatedAt:      now,
			})
		}
		return nil
	}); err != nil {
		slog.Error("purge replayed sessions failed", "principal_id", principalID.String(), "error", err)
	}
}
