package command

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	userdomain "umami-go/internal/iam/user/domain"
	"umami-go/shared/infrastructure/database"
)

// ManageUsers 承载管理员多用户管理与用户个人改密、外部身份解绑写用例，全部经 RunTx 保证事务原子性。
type ManageUsers struct {
	txMgr             database.TransactionManager
	repo              userdomain.Repository
	hasher            userdomain.PasswordHasher
	sessions          userdomain.SessionRevoker
	localLoginEnabled func() bool
}

func NewManageUsers(
	txMgr database.TransactionManager,
	repo userdomain.Repository,
	hasher userdomain.PasswordHasher,
	sessions userdomain.SessionRevoker,
) *ManageUsers {
	return &ManageUsers{
		txMgr:             txMgr,
		repo:              repo,
		hasher:            hasher,
		sessions:          sessions,
		localLoginEnabled: func() bool { return true },
	}
}

// WithLocalLoginPolicy 注入本地口令登录可用性判定函数，用于解绑外部身份时的防锁死守卫。
func (uc *ManageUsers) WithLocalLoginPolicy(fn func() bool) *ManageUsers {
	if fn != nil {
		uc.localLoginEnabled = fn
	}
	return uc
}

type CreateUserInput struct {
	Username string
	Password string
	Role     string
}

func (uc *ManageUsers) CreateUser(ctx context.Context, in CreateUserInput) (userdomain.UserView, error) {
	username, err := userdomain.NormalizeUsername(in.Username)
	if err != nil {
		return userdomain.UserView{}, err
	}
	role := in.Role
	if role == "" {
		role = userdomain.RoleUser
	}
	role, err = userdomain.ValidateRole(role)
	if err != nil {
		return userdomain.UserView{}, err
	}
	if err := userdomain.ValidatePassword(in.Password); err != nil {
		return userdomain.UserView{}, err
	}

	// Argon2id 散列在事务外计算，避免持锁期间耗尽数据库连接池。
	hash, err := uc.hasher.Hash(in.Password)
	if err != nil {
		return userdomain.UserView{}, fmt.Errorf("hash password: %w", err)
	}

	userID, err := userdomain.NewUserID()
	if err != nil {
		return userdomain.UserView{}, fmt.Errorf("generate user uuid v7: %w", err)
	}
	now := time.Now().UTC()
	u := userdomain.User{
		ID:           userID,
		Username:     username,
		PasswordHash: hash,
		Role:         role,
		Disabled:     false,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.repo.Create(txCtx, u)
	}); err != nil {
		return userdomain.UserView{}, err
	}
	return u.View(), nil
}

type UpdateUserInput struct {
	ActorID     uuid.UUID
	TargetID    uuid.UUID
	Role        *string
	Disabled    *bool
	NewPassword *string
}

func (uc *ManageUsers) UpdateUser(ctx context.Context, in UpdateUserInput) (userdomain.UserView, error) {
	var newHash string
	if in.NewPassword != nil && *in.NewPassword != "" {
		if err := userdomain.ValidatePassword(*in.NewPassword); err != nil {
			return userdomain.UserView{}, err
		}
		h, err := uc.hasher.Hash(*in.NewPassword)
		if err != nil {
			return userdomain.UserView{}, fmt.Errorf("hash reset password: %w", err)
		}
		newHash = h
	}

	var updated userdomain.User
	now := time.Now().UTC()
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, in.TargetID)
		if err != nil {
			return err
		}

		nextRole := cur.Role
		if in.Role != nil {
			r, rErr := userdomain.ValidateRole(*in.Role)
			if rErr != nil {
				return rErr
			}
			nextRole = r
		}
		nextDisabled := cur.Disabled
		if in.Disabled != nil {
			nextDisabled = *in.Disabled
		}

		// 禁止管理员停用自身或自我降权。
		if in.ActorID == in.TargetID && (nextDisabled || nextRole != userdomain.RoleAdmin) {
			return userdomain.ErrCannotModifySelf
		}

		// 若目标原本是活跃管理员，且本次操作会使其不再为活跃管理员，则校验末位管理员守卫。
		wasActiveAdmin := cur.Role == userdomain.RoleAdmin && !cur.Disabled
		willBeActiveAdmin := nextRole == userdomain.RoleAdmin && !nextDisabled
		if wasActiveAdmin && !willBeActiveAdmin {
			cnt, cErr := uc.repo.CountActiveAdmins(txCtx)
			if cErr != nil {
				return cErr
			}
			if cnt <= 1 {
				return userdomain.ErrLastActiveAdmin
			}
		}

		var uErr error
		updated, uErr = uc.repo.UpdateAdminFields(txCtx, in.TargetID, nextRole, nextDisabled, now)
		if uErr != nil {
			return uErr
		}
		if newHash != "" {
			if err := uc.repo.UpdatePasswordHash(txCtx, in.TargetID, newHash, now); err != nil {
				return err
			}
		}

		// 账号停用、角色变更或管理员重置密码时，立即在同一事务内吊销目标用户全部会话。
		needRevoke := nextDisabled || nextRole != cur.Role || newHash != ""
		if needRevoke && uc.sessions != nil {
			if err := uc.sessions.RevokeAllByPrincipal(txCtx, in.TargetID, now); err != nil {
				return fmt.Errorf("revoke target sessions: %w", err)
			}
		}
		return nil
	}); err != nil {
		return userdomain.UserView{}, err
	}
	return updated.View(), nil
}

func (uc *ManageUsers) DeleteUser(ctx context.Context, actorID, targetID uuid.UUID) error {
	if actorID == targetID {
		return userdomain.ErrCannotModifySelf
	}
	now := time.Now().UTC()
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, targetID)
		if err != nil {
			return err
		}
		if cur.Role == userdomain.RoleAdmin && !cur.Disabled {
			cnt, cErr := uc.repo.CountActiveAdmins(txCtx)
			if cErr != nil {
				return cErr
			}
			if cnt <= 1 {
				return userdomain.ErrLastActiveAdmin
			}
		}
		if uc.sessions != nil {
			if err := uc.sessions.RevokeAllByPrincipal(txCtx, targetID, now); err != nil {
				return fmt.Errorf("revoke deleted user sessions: %w", err)
			}
		}
		affected, err := uc.repo.DeleteByID(txCtx, targetID)
		if err != nil {
			return err
		}
		if affected == 0 {
			return userdomain.ErrUserNotFound
		}
		return nil
	})
}

type ChangeOwnPasswordInput struct {
	UserID          uuid.UUID
	SessionNo       string
	CurrentPassword string
	NewPassword     string
}

func (uc *ManageUsers) ChangeOwnPassword(ctx context.Context, in ChangeOwnPasswordInput) error {
	if err := userdomain.ValidatePassword(in.NewPassword); err != nil {
		return err
	}

	var storedHash string
	if err := database.RunReadTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		u, err := uc.repo.FindByID(txCtx, in.UserID)
		if err != nil {
			return err
		}
		storedHash = u.PasswordHash
		return nil
	}); err != nil {
		return err
	}

	// 已有本地口令时必须先校验当前密码；纯 SSO 建号用户首次设置本地口令允许免旧密码直接写入。
	if strings.TrimSpace(storedHash) != "" {
		if in.CurrentPassword == "" {
			return userdomain.ErrCurrentPasswordWrong
		}
		ok, err := uc.hasher.Verify(in.CurrentPassword, storedHash)
		if err != nil || !ok {
			return userdomain.ErrCurrentPasswordWrong
		}
	}
	// Argon2id 散列在事务外执行，避免长耗时计算占住数据库连接。
	newHash, err := uc.hasher.Hash(in.NewPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}

	now := time.Now().UTC()
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		if err := uc.repo.UpdatePasswordHash(txCtx, in.UserID, newHash, now); err != nil {
			return err
		}
		if uc.sessions != nil {
			if in.SessionNo != "" {
				return uc.sessions.RevokeOtherByPrincipal(txCtx, in.UserID, in.SessionNo, now)
			}
			return uc.sessions.RevokeAllByPrincipal(txCtx, in.UserID, now)
		}
		return nil
	})
}

// UnlinkIdentity 解除当前登录账号与指定外部身份提供方的绑定。
// 强防锁死守卫：当系统关闭本地口令登录或当前账号未设置本地口令时禁止解绑。
func (uc *ManageUsers) UnlinkIdentity(ctx context.Context, userID uuid.UUID, provider string) error {
	if uc.localLoginEnabled != nil && !uc.localLoginEnabled() {
		return userdomain.ErrCannotUnlinkLastAuth
	}
	cleanProvider := strings.ToLower(strings.TrimSpace(provider))
	if cleanProvider == "" {
		return userdomain.ErrIdentityNotFound
	}
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		u, err := uc.repo.FindByID(txCtx, userID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(u.PasswordHash) == "" {
			return userdomain.ErrCannotUnlinkLastAuth
		}
		affected, err := uc.repo.DeleteIdentityByProvider(txCtx, userID, cleanProvider)
		if err != nil {
			return err
		}
		if affected == 0 {
			return userdomain.ErrIdentityNotFound
		}
		return nil
	})
}
