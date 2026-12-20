package command

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	authndomain "umami-go/internal/iam/authn/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// EnsureActiveSigningKey 负责在单事务排他锁内引导、加载或轮换持久化 ES256 签发密钥（规范 §9.1）。
// 私钥密文经部署期主密钥 AES-256-GCM 静态加密存于 iam_signing_keys，保障重启与多副本跨节点一致验签。
type EnsureActiveSigningKey struct {
	txMgr     database.TransactionManager
	keys      authndomain.SigningKeyRepository
	cipher    authndomain.SigningKeyCipher
	activator authndomain.SigningKeyActivator
}

func NewEnsureActiveSigningKey(
	txMgr database.TransactionManager,
	keys authndomain.SigningKeyRepository,
	cipher authndomain.SigningKeyCipher,
	activator authndomain.SigningKeyActivator,
) *EnsureActiveSigningKey {
	return &EnsureActiveSigningKey{
		txMgr:     txMgr,
		keys:      keys,
		cipher:    cipher,
		activator: activator,
	}
}

// Handle 幂等装载当前活跃 ES256 签发密钥；空库首次启动时在事务锁保护下生成并持久化新密钥对。
// 事务提交后再激活运行期签名器，防止提交失败时内存持有未持久化私钥（通则 §3.5）。
func (uc *EnsureActiveSigningKey) Handle(ctx context.Context) (string, error) {
	now := time.Now().UTC()
	var activeKID string
	var activePKCS8 []byte

	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.keys.AcquireSigningKeyLock(txCtx); err != nil {
			return err
		}
		existing, err := uc.keys.GetActiveSigningKey(txCtx)
		if err == nil && strings.TrimSpace(existing.PrivateKeyEnc) != "" {
			der, decErr := uc.cipher.DecryptBytes(existing.PrivateKeyEnc)
			if decErr != nil {
				return fmt.Errorf("%w: %w", authndomain.ErrSigningKeyCorrupted, decErr)
			}
			if err := verifyKeyPairIntegrity(der, existing.PublicKeyPEM); err != nil {
				return fmt.Errorf("%w: %w", authndomain.ErrSigningKeyCorrupted, err)
			}
			activeKID = existing.KID
			activePKCS8 = der
			return nil
		}
		if err != nil && !errors.Is(err, authndomain.ErrSigningKeyNotFound) {
			return err
		}
		if err == nil && strings.TrimSpace(existing.PrivateKeyEnc) == "" {
			if demoteErr := uc.keys.DemoteActiveSigningKeysToVerifyOnly(txCtx); demoteErr != nil {
				return demoteErr
			}
		}

		kid, pubPEM, der, enc, genErr := uc.generateEncryptedKeyPair()
		if genErr != nil {
			return genErr
		}
		if insErr := uc.keys.InsertSigningKey(txCtx, authndomain.SigningKeyRecord{
			KID:           kid,
			PublicKeyPEM:  pubPEM,
			PrivateKeyEnc: enc,
			Status:        authndomain.SigningKeyStatusActive,
			CreatedAt:     now,
		}); insErr != nil {
			return insErr
		}
		activeKID = kid
		activePKCS8 = der
		return nil
	}); err != nil {
		return "", err
	}

	if err := uc.activator.ActivateKeyPEM(activeKID, activePKCS8); err != nil {
		return "", fmt.Errorf("activate signing key %s: %w", activeKID, err)
	}
	return activeKID, nil
}

// Rotate 生成并持久化全新活跃 ES256 密钥，同时将旧活跃密钥平滑降级为 verify_only 供未过期令牌继续验签。
func (uc *EnsureActiveSigningKey) Rotate(ctx context.Context, now time.Time) (string, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var newKID string
	var newPKCS8 []byte

	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.keys.AcquireSigningKeyLock(txCtx); err != nil {
			return err
		}
		if err := uc.keys.DemoteActiveSigningKeysToVerifyOnly(txCtx); err != nil {
			return err
		}
		kid, pubPEM, der, enc, genErr := uc.generateEncryptedKeyPair()
		if genErr != nil {
			return genErr
		}
		if insErr := uc.keys.InsertSigningKey(txCtx, authndomain.SigningKeyRecord{
			KID:           kid,
			PublicKeyPEM:  pubPEM,
			PrivateKeyEnc: enc,
			Status:        authndomain.SigningKeyStatusActive,
			CreatedAt:     now.UTC(),
		}); insErr != nil {
			return insErr
		}
		newKID = kid
		newPKCS8 = der
		return nil
	}); err != nil {
		return "", err
	}

	if err := uc.activator.ActivateKeyPEM(newKID, newPKCS8); err != nil {
		return "", fmt.Errorf("activate rotated signing key %s: %w", newKID, err)
	}
	return newKID, nil
}

func (uc *EnsureActiveSigningKey) generateEncryptedKeyPair() (kid, pubPEM string, pkcs8DER []byte, enc string, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", nil, "", fmt.Errorf("generate p256 signing key: %w", err)
	}
	pkcs8DER, err = x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", nil, "", fmt.Errorf("marshal pkcs8 signing key: %w", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", "", nil, "", fmt.Errorf("marshal pkix public key: %w", err)
	}
	pubPEM = string(pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubDER,
	}))
	enc, err = uc.cipher.EncryptBytes(pkcs8DER)
	if err != nil {
		return "", "", nil, "", fmt.Errorf("encrypt signing private key: %w", err)
	}
	kid = "es256-" + idgen.MustNewV7().String()
	return kid, pubPEM, pkcs8DER, enc, nil
}

func verifyKeyPairIntegrity(pkcs8DER []byte, expectedPubPEM string) error {
	parsedPriv, err := x509.ParsePKCS8PrivateKey(pkcs8DER)
	if err != nil {
		return fmt.Errorf("parse pkcs8 private key: %w", err)
	}
	priv, ok := parsedPriv.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return errors.New("persisted private key is not P-256 ECDSA")
	}
	block, _ := pem.Decode([]byte(expectedPubPEM))
	if block == nil {
		return errors.New("invalid persisted public key pem")
	}
	parsedPub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("parse persisted public key: %w", err)
	}
	pub, ok := parsedPub.(*ecdsa.PublicKey)
	if !ok || !priv.PublicKey.Equal(pub) {
		return errors.New("persisted private key does not match public key pem")
	}
	return nil
}
