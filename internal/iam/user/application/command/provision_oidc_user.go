package command

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	userdomain "umami-go/internal/iam/user/domain"
)

var (
	ErrOIDCAutoProvisionOff = errors.New("user: oidc auto-provisioning disabled")
	ErrOIDCIdentityConflict = errors.New("user: oidc external identity conflict")
)

// OIDCExternalProfile 表示经上游 OIDC 鉴权校验后的外部身份信息。
type OIDCExternalProfile struct {
	Provider          string
	Issuer            string
	Subject           string
	PreferredUsername string
	DisplayName       string
	Email             string
	EmailVerified     bool
	AvatarURL         string
}

// OIDCProvisionPolicy 控制外部身份自动建号、默认角色与管理员晋升策略。
type OIDCProvisionPolicy struct {
	AllowAutoProvision bool
	DefaultRole        string
	PromoteToAdmin     bool
}

// OIDCProvisionResult 返回外部身份匹配或新建后的本地账号摘要。
type OIDCProvisionResult struct {
	UserID   uuid.UUID
	Username string
	Role     string
	Disabled bool
}

// ProvisionOIDCUser 封装 OIDC 外部主体绑定、已验证邮箱唯一自动认领与无冲突自动建号写用例（规范 §2.4）。
type ProvisionOIDCUser struct {
	users userdomain.Repository
}

func NewProvisionOIDCUser(users userdomain.Repository) *ProvisionOIDCUser {
	return &ProvisionOIDCUser{users: users}
}

// HandleTx 必须在调用方已开启的读写事务内执行，确保用户创建与外部身份绑定原子提交。
func (uc *ProvisionOIDCUser) HandleTx(
	ctx context.Context,
	profile OIDCExternalProfile,
	policy OIDCProvisionPolicy,
	now time.Time,
) (OIDCProvisionResult, error) {
	ident, err := uc.users.FindIdentityBySubject(ctx, profile.Provider, profile.Issuer, profile.Subject)
	if err == nil {
		if uErr := uc.users.UpdateIdentityProfile(
			ctx,
			profile.Provider,
			profile.Issuer,
			profile.Subject,
			profile.Email,
			profile.EmailVerified,
			profile.DisplayName,
			profile.AvatarURL,
			now,
		); uErr != nil {
			return OIDCProvisionResult{}, uErr
		}
		if pErr := uc.users.UpdateUserProfile(
			ctx,
			ident.UserID,
			profile.DisplayName,
			profile.Email,
			profile.EmailVerified,
			profile.AvatarURL,
			now,
		); pErr != nil {
			return OIDCProvisionResult{}, pErr
		}
		u, fErr := uc.users.FindByID(ctx, ident.UserID)
		if fErr != nil {
			return OIDCProvisionResult{}, fErr
		}
		if policy.PromoteToAdmin && u.Role != userdomain.RoleAdmin {
			if rErr := uc.users.UpdateUserRole(ctx, u.ID, userdomain.RoleAdmin, now); rErr != nil {
				return OIDCProvisionResult{}, rErr
			}
			u.Role = userdomain.RoleAdmin
		}
		return OIDCProvisionResult{
			UserID:   u.ID,
			Username: u.Username,
			Role:     u.Role,
			Disabled: u.Disabled,
		}, nil
	}
	if !errors.Is(err, userdomain.ErrIdentityNotFound) {
		return OIDCProvisionResult{}, err
	}

	// 已验证邮箱自动认领：仅当上游明确返回 email_verified=true、本地恰好存在唯一同邮箱账号且尚未绑定同提供方外部主体时，
	// 自动完成绑定并同步昵称/头像，避免已存在的 admin 或历史账号重复建号，同时杜绝未验证邮箱劫持风险。
	if profile.EmailVerified && strings.TrimSpace(profile.Email) != "" {
		matches, emailErr := uc.users.FindByEmail(ctx, strings.TrimSpace(profile.Email))
		if emailErr != nil {
			return OIDCProvisionResult{}, emailErr
		}
		if len(matches) == 1 {
			candidate := matches[0]
			existingIdents, idListErr := uc.users.ListIdentitiesByUserID(ctx, candidate.ID)
			if idListErr != nil {
				return OIDCProvisionResult{}, idListErr
			}
			alreadyLinkedSameProvider := false
			for _, ex := range existingIdents {
				if ex.Provider == profile.Provider {
					alreadyLinkedSameProvider = true
					break
				}
			}
			if !alreadyLinkedSameProvider {
				identID, idErr := userdomain.NewUserID()
				if idErr != nil {
					return OIDCProvisionResult{}, idErr
				}
				if cErr := uc.users.CreateIdentity(ctx, userdomain.UserIdentity{
					ID:            identID,
					UserID:        candidate.ID,
					Provider:      profile.Provider,
					Issuer:        profile.Issuer,
					Subject:       profile.Subject,
					Email:         profile.Email,
					EmailVerified: profile.EmailVerified,
					DisplayName:   profile.DisplayName,
					AvatarURL:     profile.AvatarURL,
					CreatedAt:     now,
					UpdatedAt:     now,
				}); cErr != nil {
					if errors.Is(cErr, userdomain.ErrIdentityAlreadyLinked) {
						return OIDCProvisionResult{}, ErrOIDCIdentityConflict
					}
					return OIDCProvisionResult{}, cErr
				}
				if pErr := uc.users.UpdateUserProfile(
					ctx,
					candidate.ID,
					profile.DisplayName,
					profile.Email,
					profile.EmailVerified,
					profile.AvatarURL,
					now,
				); pErr != nil {
					return OIDCProvisionResult{}, pErr
				}
				if policy.PromoteToAdmin && candidate.Role != userdomain.RoleAdmin {
					if rErr := uc.users.UpdateUserRole(ctx, candidate.ID, userdomain.RoleAdmin, now); rErr != nil {
						return OIDCProvisionResult{}, rErr
					}
					candidate.Role = userdomain.RoleAdmin
				}
				return OIDCProvisionResult{
					UserID:   candidate.ID,
					Username: candidate.Username,
					Role:     candidate.Role,
					Disabled: candidate.Disabled,
				}, nil
			}
		}
	}

	if !policy.AllowAutoProvision {
		return OIDCProvisionResult{}, ErrOIDCAutoProvisionOff
	}

	// 预先探查候选用户名唯一性，避免在 PostgreSQL 事务内触发唯一键异常导致整个事务进入 aborted 状态。
	candidates := userdomain.SanitizeOIDCUsernameCandidates(profile.PreferredUsername, profile.Email, profile.Subject)
	chosenUsername := ""
	for _, cand := range candidates {
		_, findErr := uc.users.FindByUsername(ctx, cand)
		if errors.Is(findErr, userdomain.ErrUserNotFound) {
			chosenUsername = cand
			break
		}
		if findErr != nil {
			return OIDCProvisionResult{}, findErr
		}
	}
	if chosenUsername == "" {
		uidSuffix, idErr := userdomain.NewUserID()
		if idErr != nil {
			return OIDCProvisionResult{}, idErr
		}
		chosenUsername = "sso_" + strings.ReplaceAll(uidSuffix.String(), "-", "")[:16]
	}

	userID, err := userdomain.NewUserID()
	if err != nil {
		return OIDCProvisionResult{}, err
	}
	identID, err := userdomain.NewUserID()
	if err != nil {
		return OIDCProvisionResult{}, err
	}
	role := userdomain.RoleUser
	if policy.DefaultRole == userdomain.RoleViewOnly {
		role = userdomain.RoleViewOnly
	}
	if policy.PromoteToAdmin {
		role = userdomain.RoleAdmin
	}

	if err := uc.users.Create(ctx, userdomain.User{
		ID:            userID,
		Username:      chosenUsername,
		PasswordHash:  "",
		Role:          role,
		Disabled:      false,
		DisplayName:   profile.DisplayName,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		return OIDCProvisionResult{}, err
	}
	if err := uc.users.CreateIdentity(ctx, userdomain.UserIdentity{
		ID:            identID,
		UserID:        userID,
		Provider:      profile.Provider,
		Issuer:        profile.Issuer,
		Subject:       profile.Subject,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		DisplayName:   profile.DisplayName,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		if errors.Is(err, userdomain.ErrIdentityAlreadyLinked) {
			return OIDCProvisionResult{}, ErrOIDCIdentityConflict
		}
		return OIDCProvisionResult{}, err
	}
	return OIDCProvisionResult{
		UserID:   userID,
		Username: chosenUsername,
		Role:     role,
		Disabled: false,
	}, nil
}

// LinkIdentityTx 在调用方读写事务内为既有本地账号绑定外部 OIDC 主体，并拦截跨账号与同提供方重复绑定冲突。
func (uc *ProvisionOIDCUser) LinkIdentityTx(
	ctx context.Context,
	userID uuid.UUID,
	profile OIDCExternalProfile,
	now time.Time,
) error {
	existing, err := uc.users.FindIdentityBySubject(ctx, profile.Provider, profile.Issuer, profile.Subject)
	if err == nil {
		if existing.UserID != userID {
			return ErrOIDCIdentityConflict
		}
		if err := uc.users.UpdateIdentityProfile(
			ctx,
			profile.Provider,
			profile.Issuer,
			profile.Subject,
			profile.Email,
			profile.EmailVerified,
			profile.DisplayName,
			profile.AvatarURL,
			now,
		); err != nil {
			return err
		}
		return uc.users.UpdateUserProfile(
			ctx,
			userID,
			profile.DisplayName,
			profile.Email,
			profile.EmailVerified,
			profile.AvatarURL,
			now,
		)
	}
	if !errors.Is(err, userdomain.ErrIdentityNotFound) {
		return err
	}

	ownIdents, err := uc.users.ListIdentitiesByUserID(ctx, userID)
	if err != nil {
		return err
	}
	for _, ident := range ownIdents {
		if ident.Provider == profile.Provider && ident.Issuer == profile.Issuer && ident.Subject != profile.Subject {
			return ErrOIDCIdentityConflict
		}
	}

	identID, err := userdomain.NewUserID()
	if err != nil {
		return err
	}
	if err := uc.users.CreateIdentity(ctx, userdomain.UserIdentity{
		ID:            identID,
		UserID:        userID,
		Provider:      profile.Provider,
		Issuer:        profile.Issuer,
		Subject:       profile.Subject,
		Email:         profile.Email,
		EmailVerified: profile.EmailVerified,
		DisplayName:   profile.DisplayName,
		AvatarURL:     profile.AvatarURL,
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		if errors.Is(err, userdomain.ErrIdentityAlreadyLinked) {
			return ErrOIDCIdentityConflict
		}
		return err
	}
	return uc.users.UpdateUserProfile(
		ctx,
		userID,
		profile.DisplayName,
		profile.Email,
		profile.EmailVerified,
		profile.AvatarURL,
		now,
	)
}
