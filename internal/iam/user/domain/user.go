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

	MinPasswordLen = 8
	MaxPasswordLen = 128
)

var (
	ErrUserNotFound         = errors.New("user: not found")
	ErrUsernameConflict     = errors.New("user: username already exists")
	ErrInvalidUsername      = errors.New("user: invalid username")
	ErrInvalidRole          = errors.New("user: invalid role")
	ErrInvalidPassword      = errors.New("user: password length out of range")
	ErrCurrentPasswordWrong = errors.New("user: current password mismatch")
	ErrCannotModifySelf     = errors.New("user: cannot modify own admin status or delete self")
	ErrLastActiveAdmin      = errors.New("user: cannot remove or disable last active admin")
	ErrUserHasResources     = errors.New("user: cannot delete user with retained resources")
	ErrAdminRequired        = errors.New("user: admin role required")
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._@-]{2,63}$`)

// User 为账号聚合根。
type User struct {
	ID           uuid.UUID
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// UserView 为面向 HTTP 接口的安全用户视图，严禁携带密码摘要字段。
type UserView struct {
	ID        uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (u User) View() UserView {
	return UserView{
		ID:        u.ID,
		Username:  u.Username,
		Role:      u.Role,
		Disabled:  u.Disabled,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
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
	FindByID(ctx context.Context, id uuid.UUID) (User, error)
	FindByIDs(ctx context.Context, ids []uuid.UUID) ([]User, error)
	List(ctx context.Context, search string, limit, offset int32) ([]User, int64, error)
	CountActiveAdmins(ctx context.Context) (int64, error)
	UpdateAdminFields(ctx context.Context, id uuid.UUID, role string, disabled bool, updatedAt time.Time) (User, error)
	UpdatePasswordHash(ctx context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error
	DeleteByID(ctx context.Context, id uuid.UUID) (int64, error)
}
