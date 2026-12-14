package domain

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUserNotFound         = errors.New("authn: user not found")
	ErrSessionNotFound      = errors.New("authn: session not found")
	ErrInvalidCredentials   = errors.New("authn: invalid credentials")
	ErrInvalidToken         = errors.New("authn: invalid token")
	ErrMissingSessionID     = errors.New("authn: missing session id in token")
	ErrTokenExpired         = errors.New("authn: token expired")
	ErrRefreshReplay        = errors.New("authn: refresh token replay detected")
	ErrRegistrationDisabled = errors.New("authn: public registration disabled")
	ErrUsernameConflict     = errors.New("authn: username already exists")
	ErrInvalidUsername      = errors.New("authn: invalid username")
	ErrInvalidPassword      = errors.New("authn: invalid password")
)

// UserCredential 是 iam.authn 向 iam.user 声明的窄口数据视图（通则 §1.8）。
type UserCredential struct {
	UserID       uuid.UUID
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
}

// UserCredentialReader 为消费方声明的跨域窄口，由 cmd/fx/adapters.go 绑定至 iam.user。
type UserCredentialReader interface {
	FindCredentialByUsername(ctx context.Context, username string) (UserCredential, error)
}

// UserRegistrar 为自助注册用例声明的跨域窄口，由 cmd/fx/adapters.go 绑定至 iam.user。
type UserRegistrar interface {
	CreateStandardUser(ctx context.Context, id uuid.UUID, username, passwordHash string, now time.Time) error
}

// RegistrationPolicyReader 为自助注册用例声明的平台策略窄口，由 cmd/fx/adapters.go 绑定至 platform.settings。
type RegistrationPolicyReader interface {
	AllowPublicRegistration() bool
}

// PasswordHasher 抽象口令散列与等时燃烧能力（规范 §9.1）。
type PasswordHasher interface {
	Hash(plain string) (string, error)
	Verify(plain, encoded string) (bool, error)
	// BurnPasswordCycle 在所有登录早退分支支付等量 Argon2id 耗时，防止账号存在性与设密状态枚举。
	BurnPasswordCycle()
}

// TokenClaims 定义 ES256 访问令牌载荷；SessionNo（sid）不得为空。
type TokenClaims struct {
	KID         string    `json:"-"`
	SessionNo   string    `json:"sid"`
	PrincipalID uuid.UUID `json:"sub"`
	ClientID    string    `json:"cid"`
	Role        string    `json:"role"`
	IssuedAt    int64     `json:"iat"`
	ExpiresAt   int64     `json:"exp"`
}

// TokenSigner 抽象 ES256 + kid 轮换签名与验签器。
type TokenSigner interface {
	SignAccessToken(claims TokenClaims) (string, error)
	VerifyAccessToken(raw string, now time.Time) (TokenClaims, error)
	GenerateRefreshToken() (plain string, hash string, err error)
	HashRefreshToken(plain string) string
}

// SessionRecord 表示一条持久化会话记录。
type SessionRecord struct {
	SessionNo   string
	PrincipalID uuid.UUID
	ClientID    string
	RefreshHash string
	ExpiresAt   time.Time
	Now         time.Time
}

// RefreshSessionState 表示续签前读到的会话状态。
type RefreshSessionState struct {
	SessionNo   string
	PrincipalID uuid.UUID
	ClientID    string
	RefreshHash string
	ExpiresAt   time.Time
	Revoked     bool
}

// SessionRepository 仅提供三元归属判定接口，严禁提供只查存活的轻量方法（规范 §9.1）。
// 违约表现：若存在只查 sid 是否存活的方法，调用方易绕过主体与客户端归属校验。
type SessionRepository interface {
	CreateSession(ctx context.Context, rec SessionRecord) error
	IsActiveSessionFor(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) (bool, error)
	GetSessionForRefresh(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string) (RefreshSessionState, error)
	RotateRefreshCAS(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID, expectedHash, newHash string, now time.Time) (bool, error)
	RevokeSession(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) error
	RevokeAllByPrincipal(ctx context.Context, principalID uuid.UUID, now time.Time) error
	RevokeOtherByPrincipal(ctx context.Context, principalID uuid.UUID, keepSessionNo string, now time.Time) error
}

// AuthAuditRecord 表示事务外写入的认证尝试与重放处置审计记录。
type AuthAuditRecord struct {
	ID             uuid.UUID
	PrincipalID    *uuid.UUID
	IdentifierHash string
	Action         string
	Outcome        string
	Reason         string
	MaskedIP       string
	UserAgent      string
	CreatedAt      time.Time
}

// AuthAuditRepository 负责失败记账与审计落库，调用方必须在主事务外另开事务执行。
type AuthAuditRepository interface {
	RecordAttempt(ctx context.Context, rec AuthAuditRecord) error
}
