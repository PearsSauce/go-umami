package domain

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	RoleAdmin    = "admin"
	RoleUser     = "user"
	RoleViewOnly = "view-only"

	ProviderTqqSSO = "tqqsso"

	MinPasswordLen = 8
	MaxPasswordLen = 128
)

var (
	ErrUserNotFound          = errors.New("user: not found")
	ErrUsernameConflict      = errors.New("user: username already exists")
	ErrInvalidUsername       = errors.New("user: invalid username")
	ErrInvalidRole           = errors.New("user: invalid role")
	ErrInvalidPassword       = errors.New("user: password length out of range")
	ErrCurrentPasswordWrong  = errors.New("user: current password mismatch")
	ErrPasswordNotSet        = errors.New("user: local password not set")
	ErrCannotModifySelf      = errors.New("user: cannot modify own admin status or delete self")
	ErrLastActiveAdmin       = errors.New("user: cannot remove or disable last active admin")
	ErrUserHasResources      = errors.New("user: cannot delete user with retained resources")
	ErrAdminRequired         = errors.New("user: admin role required")
	ErrIdentityNotFound      = errors.New("user: external identity not found")
	ErrIdentityAlreadyLinked = errors.New("user: external identity already linked")
	ErrCannotUnlinkLastAuth  = errors.New("user: cannot unlink last available authentication method")
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{2,63}$`)

// User 为账号聚合根。
type User struct {
	ID            uuid.UUID
	Username      string
	PasswordHash  string
	Role          string
	Disabled      bool
	DisplayName   string
	Email         string
	EmailVerified bool
	AvatarURL     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// UserIdentity 描述外部 OIDC 提供方（如 TqqSSO）与本地用户的稳定绑定关系。
type UserIdentity struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	Provider      string
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	DisplayName   string
	AvatarURL     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// UserIdentityView 为面向 HTTP 接口的外部身份脱敏视图。
type UserIdentityView struct {
	Provider      string    `json:"provider"`
	Issuer        string    `json:"issuer"`
	Subject       string    `json:"subject"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"email_verified"`
	DisplayName   string    `json:"display_name"`
	AvatarURL     string    `json:"avatar_url"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (i UserIdentity) View() UserIdentityView {
	return UserIdentityView{
		Provider:      i.Provider,
		Issuer:        i.Issuer,
		Subject:       i.Subject,
		Email:         i.Email,
		EmailVerified: i.EmailVerified,
		DisplayName:   i.DisplayName,
		AvatarURL:     i.AvatarURL,
		CreatedAt:     i.CreatedAt,
		UpdatedAt:     i.UpdatedAt,
	}
}

// UserView 为面向 HTTP 接口的安全用户视图，严禁携带密码摘要字段。
type UserView struct {
	ID               uuid.UUID          `json:"id"`
	Username         string             `json:"username"`
	DisplayName      string             `json:"display_name,omitempty"`
	Email            string             `json:"email,omitempty"`
	EmailVerified    bool               `json:"email_verified,omitempty"`
	AvatarURL        string             `json:"avatar_url,omitempty"`
	Role             string             `json:"role"`
	Disabled         bool               `json:"disabled"`
	HasLocalPassword bool               `json:"has_local_password"`
	Identities       []UserIdentityView `json:"identities,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
}

func (u User) View() UserView {
	return UserView{
		ID:               u.ID,
		Username:         u.Username,
		DisplayName:      u.DisplayName,
		Email:            u.Email,
		EmailVerified:    u.EmailVerified,
		AvatarURL:        u.AvatarURL,
		Role:             u.Role,
		Disabled:         u.Disabled,
		HasLocalPassword: strings.TrimSpace(u.PasswordHash) != "",
		CreatedAt:        u.CreatedAt,
		UpdatedAt:        u.UpdatedAt,
	}
}

// NewUserID 生成符合 RFC 9562 的时间有序 UUID v7，提升 PostgreSQL 主键 B-Tree 写入局部性。
func NewUserID() (uuid.UUID, error) {
	return idgen.NewV7()
}

// NormalizeUsername 校验并规范化用户名（3..64 位，允许字母、数字与 . _ @ -）。
func NormalizeUsername(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if !usernamePattern.MatchString(u) {
		return "", ErrInvalidUsername
	}
	return u, nil
}

// SanitizeOIDCUsernameCandidates 根据上游 preferred_username、email 与 sub 生成满足本地约束的候选用户名列表。
// 当上游昵称包含中文、空格或 # 等非 ASCII 符号时自动清洗并降级到 sso_<sub前缀>，防止首次 JIT 创建因格式约束失败。
func SanitizeOIDCUsernameCandidates(preferred, email, subject string) []string {
	clean := func(raw string) string {
		raw = strings.ToLower(strings.TrimSpace(raw))
		if raw == "" {
			return ""
		}
		var b strings.Builder
		b.Grow(len(raw))
		lastSep := false
		for i := 0; i < len(raw); i++ {
			ch := raw[i]
			isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')
			isAllowedPunct := ch == '.' || ch == '_' || ch == '-'
			if isAlphaNum {
				b.WriteByte(ch)
				lastSep = false
			} else if isAllowedPunct {
				if b.Len() > 0 && !lastSep {
					b.WriteByte(ch)
					lastSep = true
				}
			} else if b.Len() > 0 && !lastSep {
				b.WriteByte('_')
				lastSep = true
			}
		}
		out := strings.TrimRight(b.String(), "._-")
		if len(out) > 48 {
			out = strings.TrimRight(out[:48], "._-")
		}
		if usernamePattern.MatchString(out) {
			return out
		}
		return ""
	}

	subClean := strings.NewReplacer("-", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(subject)))
	var subSuffix string
	for i := 0; i < len(subClean) && len(subSuffix) < 12; i++ {
		ch := subClean[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			subSuffix += string(ch)
		}
	}
	if len(subSuffix) < 4 {
		subSuffix = "user"
	}

	var candidates []string
	seen := make(map[string]struct{})
	add := func(v string) {
		if v == "" || !usernamePattern.MatchString(v) {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}
		candidates = append(candidates, v)
	}

	prefBase := clean(preferred)
	add(prefBase)
	emailLocal := ""
	if at := strings.IndexByte(email, '@'); at > 0 {
		emailLocal = clean(email[:at])
		add(emailLocal)
	}
	shortTag := subSuffix
	if len(shortTag) > 6 {
		shortTag = shortTag[len(shortTag)-6:]
	}
	if prefBase != "" {
		add(prefBase + "_" + shortTag)
	}
	if emailLocal != "" {
		add(emailLocal + "_" + shortTag)
	}
	add("sso_" + subSuffix)
	return candidates
}

// ValidateRole 校验系统角色是否处于允许白名单内。
func ValidateRole(role string) (string, error) {
	r := strings.TrimSpace(role)
	switch r {
	case RoleAdmin, RoleUser, RoleViewOnly:
		return r, nil
	default:
		return "", ErrInvalidRole
	}
}

// ValidatePassword 校验明文口令长度区间（8..128 字节）。
func ValidatePassword(plain string) error {
	if len(plain) < MinPasswordLen || len(plain) > MaxPasswordLen {
		return ErrInvalidPassword
	}
	return nil
}

// PasswordHasher 为 iam.user 消费方声明的口令散列窄口，由 cmd/fx/adapters.go 绑定至 Argon2id 实现。
type PasswordHasher interface {
	Hash(plain string) (string, error)
	Verify(plain, encoded string) (bool, error)
}

// SessionRevoker 为 iam.user 消费方声明的会话吊销窄口，确保停用、改密与删号即时生效。
type SessionRevoker interface {
	RevokeAllByPrincipal(ctx context.Context, principalID uuid.UUID, now time.Time) error
	RevokeOtherByPrincipal(ctx context.Context, principalID uuid.UUID, keepSessionNo string, now time.Time) error
}

// Repository 定义 iam.user 仓储契约；实现首行必须调用 inTx(ctx)。
type Repository interface {
	Create(ctx context.Context, u User) error
	FindByUsername(ctx context.Context, username string) (User, error)
	FindByEmail(ctx context.Context, email string) ([]User, error)
	FindByID(ctx context.Context, id uuid.UUID) (User, error)
	FindByIDs(ctx context.Context, ids []uuid.UUID) ([]User, error)
	List(ctx context.Context, search string, limit, offset int32) ([]User, int64, error)
	CountActiveAdmins(ctx context.Context) (int64, error)
	UpdateAdminFields(ctx context.Context, id uuid.UUID, role string, disabled bool, updatedAt time.Time) (User, error)
	UpdatePasswordHash(ctx context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error
	UpdateUserRole(ctx context.Context, id uuid.UUID, role string, updatedAt time.Time) error
	UpdateUserProfile(ctx context.Context, id uuid.UUID, displayName, email string, emailVerified bool, avatarURL string, updatedAt time.Time) error
	DeleteByID(ctx context.Context, id uuid.UUID) (int64, error)

	FindIdentityBySubject(ctx context.Context, provider, issuer, subject string) (UserIdentity, error)
	ListIdentitiesByUserID(ctx context.Context, userID uuid.UUID) ([]UserIdentity, error)
	CreateIdentity(ctx context.Context, ident UserIdentity) error
	UpdateIdentityProfile(ctx context.Context, provider, issuer, subject, email string, emailVerified bool, displayName, avatarURL string, updatedAt time.Time) error
	DeleteIdentityByProvider(ctx context.Context, userID uuid.UUID, provider string) (int64, error)
}
