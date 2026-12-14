package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriodSeconds = 30
	totpDigits        = 6
	totpWindowSkew    = 1
)

var (
	ErrCiphertextInvalid = errors.New("security crypto: invalid ciphertext")
)

// TOTPAndFieldCipher 提供 RFC 6238 HMAC-SHA256 6 位 TOTP 核验与 AES-256-GCM 密钥字段加密（规范 §9.1 & §11.3）。
type TOTPAndFieldCipher struct {
	aead cipher.AEAD
}

// NewTOTPAndFieldCipher 基于环境变量主密钥派生 32 字节 AES-256-GCM 加密器。
func NewTOTPAndFieldCipher(masterKey string) (*TOTPAndFieldCipher, error) {
	derived := sha256.Sum256([]byte(masterKey))
	block, err := aes.NewCipher(derived[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &TOTPAndFieldCipher{aead: gcm}, nil
}

// GenerateSecret 生成 160-bit 加密随机 Base32（无填充）TOTP 密钥。
func (t *TOTPAndFieldCipher) GenerateSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:]), nil
}

// BuildOTPAuthURI 构造标准 otpauth://totp URI（显式声明 SHA256 算法、6 位与 30s 周期）。
func (t *TOTPAndFieldCipher) BuildOTPAuthURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA256")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// EncryptSecret 使用 AES-256-GCM 对 TOTP 密钥密文落库，防止数据库泄漏明文种子。
func (t *TOTPAndFieldCipher) EncryptSecret(plain string) ([]byte, error) {
	nonce := make([]byte, t.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return t.aead.Seal(nonce, nonce, []byte(plain), nil), nil
}

// DecryptSecret 解密数据库中存储的 AES-256-GCM TOTP 密钥。
func (t *TOTPAndFieldCipher) DecryptSecret(ciphertext []byte) (string, error) {
	ns := t.aead.NonceSize()
	if len(ciphertext) < ns+1 {
		return "", ErrCiphertextInvalid
	}
	plain, err := t.aead.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
	if err != nil {
		return "", ErrCiphertextInvalid
	}
	return string(plain), nil
}

// GenerateCodeAt 计算给定 Base32 密钥在指定时刻的 6 位 RFC 6238 HMAC-SHA256 TOTP 验证码。
func GenerateCodeAt(secret string, ts time.Time) (string, int64, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", 0, err
	}
	step := ts.UTC().Unix() / totpPeriodSeconds
	return generateCodeForStep(key, step), step, nil
}

// VerifyCode 在 ±1 个时间步长窗口内以恒定时间比对 6 位 TOTP 验证码，命中后返回对应时间步长供防重放记账。
func (t *TOTPAndFieldCipher) VerifyCode(secret, code string, now time.Time) (int64, bool) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	curStep := now.UTC().Unix() / totpPeriodSeconds
	for delta := int64(-totpWindowSkew); delta <= totpWindowSkew; delta++ {
		step := curStep + delta
		if step < 0 {
			continue
		}
		expected := generateCodeForStep(key, step)
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func generateCodeForStep(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) // #nosec G115 -- step verified non-negative by caller
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	truncated := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	otp := truncated % 1_000_000
	return fmt.Sprintf("%06d", otp)
}
