package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	RecoveryCodeCount = 8
	StepUpTTL         = 5 * time.Minute

	MethodTOTP         = "totp"
	MethodRecoveryCode = "recovery_code"
)

var (
	reSixDigitTOTP = regexp.MustCompile(`^[0-9]{6}$`)
	reSceneName    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,80}$`)

	ErrTOTPNotEnrolled            = errors.New("security: totp not enrolled")
	ErrTOTPNotEnabled             = errors.New("security: totp not enabled")
	ErrTOTPAlreadyEnabled         = errors.New("security: totp already enabled")
	ErrInvalidTOTPFormat          = errors.New("security: totp code must be 6 numeric digits")
	ErrSecondFactorFailed         = errors.New("security: second factor verification failed")
	ErrPasswordNotAllowedForStepUp = errors.New("security: password cannot be used as step-up factor")
	ErrUnsupportedStepUpMethod    = errors.New("security: unsupported step-up method")
	ErrInvalidScene               = errors.New("security: invalid step-up scene")
	ErrStepUpTicketInvalid        = errors.New("security: step-up ticket expired, invalid, or already consumed")
	ErrAPIKeyForbidden            = errors.New("security: api key sessions cannot manage 2fa or step-up")
)

// TOTPRecord 表示落库后的用户 TOTP 因子（密钥以 AES-256-GCM 密文持久化，不暴露明文）。
type TOTPRecord struct {
	UserID           uuid.UUID
	SecretCiphertext []byte
	Enabled          bool
	EnrolledAt       time.Time
	VerifiedAt       *time.Time
	LastUsedStep     int64
}

// SecurityStatus 汇总当前主体的 2FA 状态及实时动态计算的可用 Step-Up 方式（不含 password，规范 §9.1）。
type SecurityStatus struct {
	Enabled                bool     `json:"enabled"`
	Enrolled               bool     `json:"enrolled"`
	RemainingRecoveryCodes int64    `json:"remaining_recovery_codes"`
	AvailableStepUpMethods []string `json:"available_step_up_methods"`
}

// TOTPEnrollmentResult 仅在首次注册当次返回 Base32 密钥与 otpauth URI。
type TOTPEnrollmentResult struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauth_uri"`
	Issuer     string `json:"issuer"`
	Period     int    `json:"period"`
	Digits     int    `json:"digits"`
}

// TOTPEnableResult 仅在激活 2FA 当次返回明文一次性恢复码，落库只留 SHA-256 摘要。
type TOTPEnableResult struct {
	Enabled       bool     `json:"enabled"`
	RecoveryCodes []string `json:"recovery_codes"`
}

// StepUpTicket 表示服务端签发的一次性高危操作再确认票据（经 X-Umami-Step-Up 请求头带回）。
type StepUpTicket struct {
	Ticket    string    `json:"ticket"`
	Scene     string    `json:"scene"`
	Method    string    `json:"method"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ComputeAvailableStepUpMethods 按主体实时活跃因子动态计算可用 Step-Up 方式；密码严禁进入此列表（规范 §9.1）。
func ComputeAvailableStepUpMethods(totpEnabled bool, unusedRecoveryCodes int64) []string {
	methods := make([]string, 0, 2)
	if totpEnabled {
		methods = append(methods, MethodTOTP)
		if unusedRecoveryCodes > 0 {
			methods = append(methods, MethodRecoveryCode)
		}
	}
	return methods
}

// ValidateTOTPCodeFormat 强制 6 位纯数字 TOTP 校验，防止将恢复码送入 6 位 TOTP 路径（规范 §9.1）。
func ValidateTOTPCodeFormat(raw string) (string, error) {
	code := strings.TrimSpace(raw)
	if !reSixDigitTOTP.MatchString(code) {
		return "", ErrInvalidTOTPFormat
	}
	return code, nil
}

// NormalizeRecoveryCode 规范化一次性恢复码（去横杠/空白并转大写）并校验长度。
func NormalizeRecoveryCode(raw string) (string, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""), " ", ""))
	if len(cleaned) != 8 {
		return "", ErrSecondFactorFailed
	}
	return cleaned[:4] + "-" + cleaned[4:], nil
}

// HashToken 对恢复码或 Step-Up 一次性票据计算 SHA-256 摘要，避免明文落库。
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// GenerateRecoveryCodes 生成 8 组加密随机 XXXX-XXXX 一次性恢复码及对应 SHA-256 摘要。
func GenerateRecoveryCodes() ([]string, []string, error) {
	plain := make([]string, 0, RecoveryCodeCount)
	hashes := make([]string, 0, RecoveryCodeCount)
	for i := 0; i < RecoveryCodeCount; i++ {
		var buf [5]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, nil, err
		}
		enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf[:])
		code := enc[:4] + "-" + enc[4:8]
		plain = append(plain, code)
		hashes = append(hashes, HashToken(code))
	}
	return plain, hashes, nil
}

// GenerateStepUpRawTicket 生成高熵一次性 Step-Up 票据明文及其 SHA-256 摘要。
func GenerateStepUpRawTicket() (string, string, error) {
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", err
	}
	raw := "st_" + hex.EncodeToString(buf[:])
	return raw, HashToken(raw), nil
}

// ValidateStepUpMethod 拒绝 password 作为再确认因子，仅允许 totp 与 recovery_code 两条独立路径。
func ValidateStepUpMethod(raw string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(raw))
	switch m {
	case MethodTOTP:
		return MethodTOTP, nil
	case MethodRecoveryCode:
		return MethodRecoveryCode, nil
	case "password":
		return "", ErrPasswordNotAllowedForStepUp
	default:
		return "", ErrUnsupportedStepUpMethod
	}
}

// ValidateScene 校验 Step-Up 场景码（如 platform.settings.write / me.iam.security.write）。
func ValidateScene(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !reSceneName.MatchString(s) {
		return "", ErrInvalidScene
	}
	return s, nil
}
