package oidc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// FieldCipher 使用基于 FIELD_ENCRYPTION_KEY 派生的 AES-256-GCM 对 PKCE code_verifier 与上游 refresh_token 进行静态加密。
type FieldCipher struct {
	aead cipher.AEAD
}

// NewFieldCipher 从部署期主密钥派生独立的 OIDC 字段加密密钥。
func NewFieldCipher(masterKey string) (*FieldCipher, error) {
	sum := sha256.Sum256([]byte("umami-oidc-field-v1:" + masterKey))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("init oidc aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init oidc gcm: %w", err)
	}
	return &FieldCipher{aead: aead}, nil
}

// Encrypt 将明文加密为 Base64URL（无填充）密文；空字符串返回空字符串。
func (c *FieldCipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt 解密 Encrypt 生成的密文；密文损坏或密钥不匹配时返回错误。
func (c *FieldCipher) Decrypt(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode encrypted field: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) <= nonceSize {
		return "", errors.New("oidc: ciphertext too short")
	}
	plain, err := c.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt field: %w", err)
	}
	return string(plain), nil
}
