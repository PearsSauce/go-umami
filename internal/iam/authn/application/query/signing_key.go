package query

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"strings"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/infrastructure/database"
)

// GetVerifyPublicKey 按 kid 在只读事务内查询 active / verify_only 公钥，
// 支撑 ES256 跨节点验签与密钥平滑轮换。
type GetVerifyPublicKey struct {
	txMgr database.TransactionManager
	keys  authndomain.SigningKeyRepository
}

func NewGetVerifyPublicKey(txMgr database.TransactionManager, keys authndomain.SigningKeyRepository) *GetVerifyPublicKey {
	return &GetVerifyPublicKey{txMgr: txMgr, keys: keys}
}

func (q *GetVerifyPublicKey) Handle(ctx context.Context, kid string) (*ecdsa.PublicKey, bool) {
	trimmed := strings.TrimSpace(kid)
	if trimmed == "" {
		return nil, false
	}
	var pubPEM string
	if err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		var rErr error
		pubPEM, rErr = q.keys.GetVerifiablePublicKeyByKID(txCtx, trimmed)
		return rErr
	}); err != nil {
		return nil, false
	}
	block, _ := pem.Decode([]byte(pubPEM))
	if block == nil {
		return nil, false
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, false
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, false
	}
	return pub, true
}
