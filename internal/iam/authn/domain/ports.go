package domain

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUserNotFound           = errors.New("authn: user not found")
	ErrSessionNotFound        = errors.New("authn: session not found")
	ErrInvalidCredentials     = errors.New("authn: invalid credentials")
	ErrInvalidToken           = errors.New("authn: invalid token")
	ErrMissingSessionID       = errors.New("authn: missing session id in token")
	ErrTokenExpired           = errors.New("authn: token expired")
	ErrRefreshReplay          = errors.New("authn: refresh token replay detected")
	ErrRegistrationDisabled   = errors.New("authn: public registration disabled")
	ErrLocalLoginDisabled     = errors.New("authn: local password login disabled")
	ErrUsernameConflict       = errors.New("authn: username already exists")
	ErrInvalidUsername        = errors.New("authn: invalid username")
	ErrInvalidPassword        = errors.New("authn: invalid password")
	ErrOIDCDisabled           = errors.New("authn: oidc sso disabled")
	ErrOIDCTransactionInvalid = errors.New("authn: oidc transaction invalid or expired")
	ErrOIDCAutoProvisionOff   = errors.New("authn: oidc auto provisioning disabled")
	ErrOIDCIdentityConflict   = errors.New("authn: oidc external identity already linked")
	ErrOIDCUserDisabled       = errors.New("authn: oidc linked local user is disabled")
	ErrOIDCProviderError      = errors.New("authn: oidc upstream provider error")
	ErrSigningKeyNotReady     = errors.New("authn: active signing key not initialized")
	ErrSigningKeyNotFound     = errors.New("authn: signing key not found")
	ErrSigningKeyCorrupted    = errors.New("authn: persisted signing key failed decryption or integrity check")
)

const (
	OIDCProviderTqqSSO = "tqqsso"
	OIDCIntentLogin    = "login"
	OIDCIntentLink     = "link"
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

// OIDCPolicyReader 为 OIDC 自动建号与默认角色策略声明的动态读取窄口（通则 §1.8）。
type OIDCPolicyReader interface {
	OIDCAutoProvision() bool
	OIDCDefaultRole() string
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

// OIDCExternalProfile 表示通过上游 ID Token 验签提取的外部身份档案。
type OIDCExternalProfile struct {
	Provider          string
	Issuer            string
	Subject           string
	Email             string
	EmailVerified     bool
	DisplayName       string
	PreferredUsername string
	AvatarURL         string
}

// OIDCProvisionResult 表示 OIDC 登录解析或自动建号后的本地用户结果。
type OIDCProvisionResult struct {
	UserID   uuid.UUID
	Username string
	Role     string
	Disabled bool
}

// OIDCProvisionPolicy 封装一次 OIDC 回调解析时的动态自动建号、默认角色与管理员提权策略。
type OIDCProvisionPolicy struct {
	AllowAutoProvision bool
	DefaultRole        string
	PromoteToAdmin     bool
}

// OIDCUserProvisioner 为 iam.authn 向 iam.user 声明的 OIDC 身份解析与绑定窄口（通则 §1.8）。
type OIDCUserProvisioner interface {
	ResolveOrProvisionOIDCUser(ctx context.Context, profile OIDCExternalProfile, policy OIDCProvisionPolicy, now time.Time) (OIDCProvisionResult, error)
	LinkOIDCIdentity(ctx context.Context, userID uuid.UUID, profile OIDCExternalProfile, now time.Time) error
}

// OIDCSessionRecord 描述绑定外部 OIDC 会话元数据的本地会话记录。
type OIDCSessionRecord struct {
	SessionNo          string
	PrincipalID        uuid.UUID
	ClientID           string
	RefreshHash        string
	ExpiresAt          time.Time
	Now                time.Time
	ExternalProvider   string
	ExternalIssuer     string
	ExternalSubject    string
	ExternalSID        string
	ExternalRefreshEnc string
}

// ExternalSessionMeta 为本地登出吊销会话时返回的上游联动吊销元数据。
type ExternalSessionMeta struct {
	ExternalProvider   string
	ExternalIssuer     string
	ExternalRefreshEnc string
}

// OIDCTransactionRecord 描述单次 OIDC 授权登录或账号绑定事务状态。
type OIDCTransactionRecord struct {
	StateHash       string
	BindingHash     string
	Intent          string
	LinkUserID      *uuid.UUID
	Nonce           string
	CodeVerifierEnc string
	ReturnTo        string
	ExpiresAt       time.Time
	CreatedAt       time.Time
}

// OIDCRepository 负责 OIDC 会话扩展字段、一次性授权事务与 Back-Channel Logout jti 原子存储。
type OIDCRepository interface {
	CreateOIDCSession(ctx context.Context, rec OIDCSessionRecord) error
	RevokeSessionReturningExternal(ctx context.Context, sessionNo string, principalID uuid.UUID, clientID string, now time.Time) (ExternalSessionMeta, error)
	RevokeSessionsByExternalSID(ctx context.Context, issuer, subject, sid string, now time.Time) (int64, error)
	RevokeSessionsByExternalSIDOnly(ctx context.Context, issuer, sid string, now time.Time) (int64, error)
	RevokeSessionsByExternalSubject(ctx context.Context, issuer, subject string, now time.Time) (int64, error)
	InsertOIDCTransaction(ctx context.Context, rec OIDCTransactionRecord) error
	ConsumeOIDCTransaction(ctx context.Context, stateHash, bindingHash string, now time.Time) (OIDCTransactionRecord, error)
	DeleteExpiredOIDCTransactions(ctx context.Context, now time.Time) (int64, error)
	ConsumeLogoutJTI(ctx context.Context, jti, issuer string, expiresAt, now time.Time) (bool, error)
	DeleteExpiredLogoutJTIs(ctx context.Context, now time.Time) (int64, error)
}

const (
	SigningKeyStatusActive     = "active"
	SigningKeyStatusVerifyOnly = "verify_only"
	SigningKeyStatusRetired    = "retired"
)

// SigningKeyRecord 表示持久化在 iam_signing_keys 中的 ES256 密钥对元数据与加密私钥。
type SigningKeyRecord struct {
	KID           string
	PublicKeyPEM  string
	PrivateKeyEnc string
	Status        string
	CreatedAt     time.Time
}

// SigningKeyRepository 负责 ES256 签发密钥的持久化与跨副本验签公钥读取；所有方法必须在事务内调用。
type SigningKeyRepository interface {
	AcquireSigningKeyLock(ctx context.Context) error
	GetActiveSigningKey(ctx context.Context) (SigningKeyRecord, error)
	GetVerifiablePublicKeyByKID(ctx context.Context, kid string) (string, error)
	InsertSigningKey(ctx context.Context, rec SigningKeyRecord) error
	DemoteActiveSigningKeysToVerifyOnly(ctx context.Context) error
}

// SigningKeyCipher 抽象部署期主密钥对持久化私钥字节的对称认证加密（AES-256-GCM）。
type SigningKeyCipher interface {
	EncryptBytes(plain []byte) (string, error)
	DecryptBytes(encoded string) ([]byte, error)
}

// SigningKeyActivator 抽象将已持久化的 P-256 活跃签发密钥装配到运行期签名器的动作。
type SigningKeyActivator interface {
	ActivateKeyPEM(kid string, pkcs8DER []byte) error
}

// AuthnPurger 定义保留期 GC 清理过期会话、认证审计与 OIDC 临时表记录的事务内仓储契约。
type AuthnPurger interface {
	PurgeExpiredAuthRecords(ctx context.Context, sessionCutoff, auditCutoff, oidcCutoff time.Time, batchLimit int32) (sessionsDeleted, auditsDeleted int64, err error)
	CountExpiredAuthRecords(ctx context.Context, sessionCutoff, auditCutoff time.Time) (sessionsCount, auditsCount int64, err error)
}
