package crypto

import (
	"context"
	"fmt"
	"time"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/infrastructure/database"
)

// Verifier 登记于规范 §4.5 自持事务适配器表：
// 被 shared/infrastructure/http/auth 鉴权中间件直接调用，在单一只读视图完成三元会话归属核验。
// 只开 RunReadTx，不嵌套，不执行外部 I/O，不加存活缓存（确保改密/停用/注销即时生效）。
type Verifier struct {
	txMgr    database.TransactionManager
	signer   authndomain.TokenSigner
	sessions authndomain.SessionRepository
}

func NewVerifier(txMgr database.TransactionManager, signer authndomain.TokenSigner, sessions authndomain.SessionRepository) *Verifier {
	return &Verifier{txMgr: txMgr, signer: signer, sessions: sessions}
}

// VerifyActiveToken 校验 ES256 签名与 sid，并在只读事务中验证 (session_no, principal_id, client_id) 三元归属。
func (v *Verifier) VerifyActiveToken(ctx context.Context, rawToken string, now time.Time) (authndomain.TokenClaims, error) {
	claims, err := v.signer.VerifyAccessToken(rawToken, now)
	if err != nil {
		return authndomain.TokenClaims{}, err
	}
	var active bool
	if err := database.RunReadTx(ctx, v.txMgr, func(txCtx context.Context) error {
		var checkErr error
		active, checkErr = v.sessions.IsActiveSessionFor(txCtx, claims.SessionNo, claims.PrincipalID, claims.ClientID, now)
		return checkErr
	}); err != nil {
		return authndomain.TokenClaims{}, fmt.Errorf("verify session liveness: %w", err)
	}
	if !active {
		return authndomain.TokenClaims{}, authndomain.ErrInvalidToken
	}
	return claims, nil
}
