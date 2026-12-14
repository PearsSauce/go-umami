package crypto

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// 2026-12-14 定案：口令散列采用 Argon2id（m=64M, t=3, p=4, keyLen=32），参数编码在散列串内。
	argonMemoryKiB uint32 = 64 * 1024
	argonTime      uint32 = 3
	argonThreads   uint8  = 4
	argonKeyLen    uint32 = 32
	argonSaltLen          = 16
	minPasswordLen        = 8
	maxPasswordLen        = 128
)

var (
	ErrPasswordLength = errors.New("authn: password length out of range")
	ErrInvalidHash    = errors.New("authn: malformed argon2id hash")
)

// Argon2idHasher 实现符合安全基线 §9.1 的口令散列器。
type Argon2idHasher struct {
	burnSalt []byte
}

func NewArgon2idHasher() *Argon2idHasher {
	return &Argon2idHasher{
		burnSalt: []byte("umami-burn-salt!"),
	}
}

func (h *Argon2idHasher) Hash(plain string) (string, error) {
	if len(plain) < minPasswordLen || len(plain) > maxPasswordLen {
		return "", ErrPasswordLength
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	sum := argon2.IDKey([]byte(plain), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

func (h *Argon2idHasher) Verify(plain, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrInvalidHash
	}
	var mem, iter uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iter, &threads); err != nil {
		return false, fmt.Errorf("%w: %w", ErrInvalidHash, err)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrInvalidHash, err)
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrInvalidHash, err)
	}
	if len(expected) == 0 || len(expected) > 1024 {
		return false, ErrInvalidHash
	}
	actual := argon2.IDKey([]byte(plain), salt, iter, mem, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

// BurnPasswordCycle 用于登录早退分支等时消耗，防止客户端凭耗时分布枚举账号状态（通则 §8.1）。
func (h *Argon2idHasher) BurnPasswordCycle() {
	_ = argon2.IDKey([]byte("umami-constant-burn-cycle"), h.burnSalt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}
