package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
)

const signingKeyDomainPrefix = "umami-authn-es256-key-v1:"

// SigningKeyCipher 基于 FIELD_ENCRYPTION_KEY 派生独立域密钥，以 AES-256-GCM 加密持久化 ES256 私钥，
// 防止数据库静态副本泄露可直接伪造访问令牌（通则 §2.3）。
type SigningKeyCipher struct {
	aead cipher.AEAD
}

func NewSigningKeyCipher(masterKey string) (*SigningKeyCipher, error) {
	sum := sha256.Sum256([]byte(signingKeyDomainPrefix + masterKey))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("init signing key aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init signing key gcm: %w", err)
	}
	return &SigningKeyCipher{aead: aead}, nil
}

func (c *SigningKeyCipher) EncryptBytes(plain []byte) (string, error) {
	if len(plain) == 0 {
		return "", errors.New("es256: empty private key material")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate signing key nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, plain, nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (c *SigningKeyCipher) DecryptBytes(encoded string) ([]byte, error) {
	if encoded == "" {
		return nil, errors.New("es256: empty encrypted private key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode encrypted signing key: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) <= nonceSize {
		return nil, errors.New("es256: encrypted signing key too short")
	}
	plain, err := c.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt signing key: %w", err)
	}
	return plain, nil
}

// ParseP256PrivateKeyPKCS8 解析 PKCS#8 DER 字节并校验其为 P-256 ECDSA 私钥。
func ParseP256PrivateKeyPKCS8(der []byte) (*ecdsa.PrivateKey, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse pkcs8 private key: %w", err)
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return nil, errors.New("es256: private key is not P-256 ECDSA")
	}
	return priv, nil
}

// ParseP256PublicKeyPEM 解析 PKIX PEM 公钥并校验其为 P-256 ECDSA 公钥。
func ParseP256PublicKeyPEM(pemText string) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, errors.New("es256: invalid public key pem")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse pkix public key: %w", err)
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("es256: public key is not P-256 ECDSA")
	}
	return pub, nil
}
