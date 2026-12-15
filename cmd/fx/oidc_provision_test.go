package fxapp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
	userdomain "umami-go/internal/iam/user/domain"
)

type memUserRepo struct {
	users      map[uuid.UUID]userdomain.User
	identities []userdomain.UserIdentity
}

func newMemUserRepo() *memUserRepo {
	return &memUserRepo{users: make(map[uuid.UUID]userdomain.User)}
}

func (m *memUserRepo) Create(_ context.Context, u userdomain.User) error {
	for _, ex := range m.users {
		if ex.Username == u.Username {
			return userdomain.ErrUsernameConflict
		}
	}
	m.users[u.ID] = u
	return nil
}

func (m *memUserRepo) FindByUsername(_ context.Context, username string) (userdomain.User, error) {
	for _, u := range m.users {
		if u.Username == username {
			return u, nil
		}
	}
	return userdomain.User{}, userdomain.ErrUserNotFound
}

func (m *memUserRepo) FindByEmail(_ context.Context, email string) ([]userdomain.User, error) {
	var out []userdomain.User
	for _, u := range m.users {
		if strings.EqualFold(u.Email, email) {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *memUserRepo) FindByID(_ context.Context, id uuid.UUID) (userdomain.User, error) {
	u, ok := m.users[id]
	if !ok {
		return userdomain.User{}, userdomain.ErrUserNotFound
	}
	return u, nil
}

func (m *memUserRepo) FindByIDs(_ context.Context, ids []uuid.UUID) ([]userdomain.User, error) {
	var out []userdomain.User
	for _, id := range ids {
		if u, ok := m.users[id]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *memUserRepo) List(_ context.Context, _ string, _, _ int32) ([]userdomain.User, int64, error) {
	return nil, 0, nil
}
func (m *memUserRepo) CountActiveAdmins(_ context.Context) (int64, error) { return 1, nil }
func (m *memUserRepo) UpdateAdminFields(_ context.Context, id uuid.UUID, role string, disabled bool, updatedAt time.Time) (userdomain.User, error) {
	u := m.users[id]
	u.Role = role
	u.Disabled = disabled
	u.UpdatedAt = updatedAt
	m.users[id] = u
	return u, nil
}
func (m *memUserRepo) UpdatePasswordHash(_ context.Context, id uuid.UUID, hash string, updatedAt time.Time) error {
	u := m.users[id]
	u.PasswordHash = hash
	u.UpdatedAt = updatedAt
	m.users[id] = u
	return nil
}
func (m *memUserRepo) UpdateUserRole(_ context.Context, id uuid.UUID, role string, updatedAt time.Time) error {
	u := m.users[id]
	u.Role = role
	u.UpdatedAt = updatedAt
	m.users[id] = u
	return nil
}
func (m *memUserRepo) UpdateUserProfile(_ context.Context, id uuid.UUID, displayName, email string, emailVerified bool, avatarURL string, updatedAt time.Time) error {
	u := m.users[id]
	if displayName != "" {
		u.DisplayName = displayName
	}
	if email != "" {
		u.Email = email
		u.EmailVerified = emailVerified
	}
	if avatarURL != "" {
		u.AvatarURL = avatarURL
	}
	u.UpdatedAt = updatedAt
	m.users[id] = u
	return nil
}
func (m *memUserRepo) DeleteByID(_ context.Context, id uuid.UUID) (int64, error) {
	delete(m.users, id)
	return 1, nil
}
func (m *memUserRepo) FindIdentityBySubject(_ context.Context, provider, issuer, subject string) (userdomain.UserIdentity, error) {
	for _, it := range m.identities {
		if it.Provider == provider && it.Issuer == issuer && it.Subject == subject {
			return it, nil
		}
	}
	return userdomain.UserIdentity{}, userdomain.ErrIdentityNotFound
}
func (m *memUserRepo) ListIdentitiesByUserID(_ context.Context, userID uuid.UUID) ([]userdomain.UserIdentity, error) {
	var out []userdomain.UserIdentity
	for _, it := range m.identities {
		if it.UserID == userID {
			out = append(out, it)
		}
	}
	return out, nil
}
func (m *memUserRepo) CreateIdentity(_ context.Context, ident userdomain.UserIdentity) error {
	m.identities = append(m.identities, ident)
	return nil
}
func (m *memUserRepo) UpdateIdentityProfile(_ context.Context, provider, issuer, subject, email string, emailVerified bool, displayName, avatarURL string, updatedAt time.Time) error {
	for i := range m.identities {
		if m.identities[i].Provider == provider && m.identities[i].Issuer == issuer && m.identities[i].Subject == subject {
			m.identities[i].Email = email
			m.identities[i].EmailVerified = emailVerified
			m.identities[i].DisplayName = displayName
			m.identities[i].AvatarURL = avatarURL
			m.identities[i].UpdatedAt = updatedAt
		}
	}
	return nil
}
func (m *memUserRepo) DeleteIdentityByProvider(_ context.Context, _ uuid.UUID, _ string) (int64, error) {
	return 0, nil
}

func TestOIDCVerifiedEmailClaimAndAutoProvisionPolicies(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	repo := newMemUserRepo()
	adapter := NewOIDCUserProvisionerAdapter(repo)

	// 1. 预置本地 admin 账号（已带邮箱，尚未绑定青桔通行证）。
	adminID := uuid.New()
	_ = repo.Create(ctx, userdomain.User{
		ID:            adminID,
		Username:      "admin",
		Role:          userdomain.RoleAdmin,
		Email:         "1645253@qq.com",
		EmailVerified: true,
		CreatedAt:     now,
		UpdatedAt:     now,
	})

	// 2. 未验证邮箱不得认领已有账号；当关闭自动建号时应明确拒绝。
	_, err := adapter.ResolveOrProvisionOIDCUser(ctx, authndomain.OIDCExternalProfile{
		Provider:      "tqqsso",
		Issuer:        "https://accounts.tqq.me",
		Subject:       "sub-unverified",
		Email:         "1645253@qq.com",
		EmailVerified: false,
		DisplayName:   "未验证用户",
	}, authndomain.OIDCProvisionPolicy{AllowAutoProvision: false, DefaultRole: "user"}, now)
	if !errors.Is(err, authndomain.ErrOIDCAutoProvisionOff) {
		t.Fatalf("expected ErrOIDCAutoProvisionOff for unverified email, got %v", err)
	}

	// 3. 已验证邮箱自动认领本地唯一匹配且未绑定的 admin，不重复建号并同步昵称与头像。
	claimed, err := adapter.ResolveOrProvisionOIDCUser(ctx, authndomain.OIDCExternalProfile{
		Provider:      "tqqsso",
		Issuer:        "https://accounts.tqq.me",
		Subject:       "sub-admin-001",
		Email:         "1645253@qq.com",
		EmailVerified: true,
		DisplayName:   "青桔#0001",
		AvatarURL:     "https://accounts.tqq.me/avatar/1.png",
	}, authndomain.OIDCProvisionPolicy{AllowAutoProvision: false, DefaultRole: "user", PromoteToAdmin: true}, now)
	if err != nil {
		t.Fatalf("verified-email claim failed: %v", err)
	}
	if claimed.UserID != adminID || claimed.Username != "admin" || len(repo.users) != 1 {
		t.Fatalf("expected existing admin claimed without duplicate user, got %+v total_users=%d", claimed, len(repo.users))
	}
	if repo.users[adminID].DisplayName != "青桔#0001" || repo.users[adminID].AvatarURL != "https://accounts.tqq.me/avatar/1.png" {
		t.Fatalf("expected profile synced onto claimed admin, got %+v", repo.users[adminID])
	}

	// 4. 另一个不同 sub 即使携带相同邮箱，也不得劫持已绑定同提供方的 admin 账号；若允许自动建号则新建独立用户并应用默认角色。
	fresh, err := adapter.ResolveOrProvisionOIDCUser(ctx, authndomain.OIDCExternalProfile{
		Provider:          "tqqsso",
		Issuer:            "https://accounts.tqq.me",
		Subject:           "sub-new-member-99",
		Email:             "member@example.com",
		EmailVerified:     true,
		DisplayName:       "新成员",
		PreferredUsername: "new_member",
		AvatarURL:         "https://accounts.tqq.me/avatar/99.png",
	}, authndomain.OIDCProvisionPolicy{AllowAutoProvision: true, DefaultRole: "view-only"}, now)
	if err != nil {
		t.Fatalf("auto-provision failed: %v", err)
	}
	if fresh.UserID == adminID || fresh.Role != userdomain.RoleViewOnly || fresh.Username != "new_member" {
		t.Fatalf("unexpected auto-provisioned user: %+v", fresh)
	}
	if repo.users[fresh.UserID].DisplayName != "新成员" || repo.users[fresh.UserID].Email != "member@example.com" {
		t.Fatalf("expected synced fields on auto-provisioned user, got %+v", repo.users[fresh.UserID])
	}
}
