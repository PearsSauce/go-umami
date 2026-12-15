package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	userdomain "umami-go/internal/iam/user/domain"
	"umami-go/internal/iam/user/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// UserRepo 实现 iam.user 仓储接口，所有方法首行必须通过 inTx(ctx) 获取事务句柄。
type UserRepo struct{}

func NewUserRepo() *UserRepo {
	return &UserRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func mapRow(row db.IamUser) userdomain.User {
	return userdomain.User{
		ID:            row.ID,
		Username:      row.Username,
		PasswordHash:  row.PasswordHash,
		Role:          row.Role,
		Disabled:      row.Disabled,
		DisplayName:   row.DisplayName,
		Email:         row.Email,
		EmailVerified: row.EmailVerified,
		AvatarURL:     row.AvatarUrl,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func (r *UserRepo) Create(ctx context.Context, u userdomain.User) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateUser(ctx, db.CreateUserParams{
		ID:            u.ID,
		Username:      u.Username,
		PasswordHash:  u.PasswordHash,
		Role:          u.Role,
		Disabled:      u.Disabled,
		DisplayName:   u.DisplayName,
		Email:         u.Email,
		EmailVerified: u.EmailVerified,
		AvatarUrl:     u.AvatarURL,
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return userdomain.ErrUsernameConflict
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

func (r *UserRepo) FindByUsername(ctx context.Context, username string) (userdomain.User, error) {
	q, err := inTx(ctx)
	if err != nil {
		return userdomain.User{}, err
	}
	row, err := q.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return userdomain.User{}, userdomain.ErrUserNotFound
		}
		return userdomain.User{}, fmt.Errorf("select user by username: %w", err)
	}
	return mapRow(row), nil
}

func (r *UserRepo) FindByEmail(ctx context.Context, email string) ([]userdomain.User, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListUsersByEmail(ctx, email)
	if err != nil {
		return nil, fmt.Errorf("select users by email: %w", err)
	}
	out := make([]userdomain.User, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapRow(row))
	}
	return out, nil
}

func (r *UserRepo) FindByID(ctx context.Context, id uuid.UUID) (userdomain.User, error) {
	q, err := inTx(ctx)
	if err != nil {
		return userdomain.User{}, err
	}
	row, err := q.GetUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return userdomain.User{}, userdomain.ErrUserNotFound
		}
		return userdomain.User{}, fmt.Errorf("select user by id: %w", err)
	}
	return mapRow(row), nil
}

func (r *UserRepo) FindByIDs(ctx context.Context, ids []uuid.UUID) ([]userdomain.User, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []userdomain.User{}, nil
	}
	rows, err := q.ListUsersByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list users by ids: %w", err)
	}
	out := make([]userdomain.User, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapRow(row))
	}
	return out, nil
}

func (r *UserRepo) List(ctx context.Context, search string, limit, offset int32) ([]userdomain.User, int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, 0, err
	}
	total, err := q.CountUsers(ctx, search)
	if err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}
	rows, err := q.ListUsers(ctx, db.ListUsersParams{
		Column1: search,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}
	out := make([]userdomain.User, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapRow(row))
	}
	return out, total, nil
}

func (r *UserRepo) CountActiveAdmins(ctx context.Context) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	cnt, err := q.CountActiveAdmins(ctx)
	if err != nil {
		return 0, fmt.Errorf("count active admins: %w", err)
	}
	return cnt, nil
}

func (r *UserRepo) UpdateAdminFields(ctx context.Context, id uuid.UUID, role string, disabled bool, updatedAt time.Time) (userdomain.User, error) {
	q, err := inTx(ctx)
	if err != nil {
		return userdomain.User{}, err
	}
	row, err := q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{
		ID:        id,
		Role:      role,
		Disabled:  disabled,
		UpdatedAt: updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return userdomain.User{}, userdomain.ErrUserNotFound
		}
		return userdomain.User{}, fmt.Errorf("update user admin fields: %w", err)
	}
	return mapRow(row), nil
}

func mapIdentityRow(row db.IamUserIdentity) userdomain.UserIdentity {
	return userdomain.UserIdentity{
		ID:            row.ID,
		UserID:        row.UserID,
		Provider:      row.Provider,
		Issuer:        row.Issuer,
		Subject:       row.Subject,
		Email:         row.Email,
		EmailVerified: row.EmailVerified,
		DisplayName:   row.DisplayName,
		AvatarURL:     row.AvatarUrl,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func (r *UserRepo) UpdatePasswordHash(ctx context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpdateUserPasswordHash(ctx, db.UpdateUserPasswordHashParams{
		ID:           id,
		PasswordHash: passwordHash,
		UpdatedAt:    updatedAt,
	}); err != nil {
		return fmt.Errorf("update user password hash: %w", err)
	}
	return nil
}

func (r *UserRepo) UpdateUserRole(ctx context.Context, id uuid.UUID, role string, updatedAt time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpdateUserRole(ctx, db.UpdateUserRoleParams{
		ID:        id,
		Role:      role,
		UpdatedAt: updatedAt,
	}); err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	return nil
}

func (r *UserRepo) UpdateUserProfile(
	ctx context.Context,
	id uuid.UUID,
	displayName, email string,
	emailVerified bool,
	avatarURL string,
	updatedAt time.Time,
) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpdateUserProfile(ctx, db.UpdateUserProfileParams{
		ID:        id,
		Column2:   displayName,
		Column3:   email,
		Column4:   emailVerified,
		Column5:   avatarURL,
		UpdatedAt: updatedAt,
	}); err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	return nil
}

func (r *UserRepo) DeleteByID(ctx context.Context, id uuid.UUID) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	affected, err := q.DeleteUserByID(ctx, id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return 0, userdomain.ErrUserHasResources
		}
		return 0, fmt.Errorf("delete user: %w", err)
	}
	return affected, nil
}

func (r *UserRepo) FindIdentityBySubject(ctx context.Context, provider, issuer, subject string) (userdomain.UserIdentity, error) {
	q, err := inTx(ctx)
	if err != nil {
		return userdomain.UserIdentity{}, err
	}
	row, err := q.GetUserIdentityBySubject(ctx, db.GetUserIdentityBySubjectParams{
		Provider: provider,
		Issuer:   issuer,
		Subject:  subject,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return userdomain.UserIdentity{}, userdomain.ErrIdentityNotFound
		}
		return userdomain.UserIdentity{}, fmt.Errorf("select user identity: %w", err)
	}
	return mapIdentityRow(row), nil
}

func (r *UserRepo) ListIdentitiesByUserID(ctx context.Context, userID uuid.UUID) ([]userdomain.UserIdentity, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListUserIdentitiesByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list user identities: %w", err)
	}
	out := make([]userdomain.UserIdentity, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapIdentityRow(row))
	}
	return out, nil
}

func (r *UserRepo) CreateIdentity(ctx context.Context, ident userdomain.UserIdentity) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateUserIdentity(ctx, db.CreateUserIdentityParams{
		ID:            ident.ID,
		UserID:        ident.UserID,
		Provider:      ident.Provider,
		Issuer:        ident.Issuer,
		Subject:       ident.Subject,
		Email:         ident.Email,
		EmailVerified: ident.EmailVerified,
		DisplayName:   ident.DisplayName,
		AvatarUrl:     ident.AvatarURL,
		CreatedAt:     ident.CreatedAt,
		UpdatedAt:     ident.UpdatedAt,
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return userdomain.ErrIdentityAlreadyLinked
		}
		return fmt.Errorf("insert user identity: %w", err)
	}
	return nil
}

func (r *UserRepo) UpdateIdentityProfile(
	ctx context.Context,
	provider, issuer, subject, email string,
	emailVerified bool,
	displayName, avatarURL string,
	updatedAt time.Time,
) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.UpdateUserIdentityProfile(ctx, db.UpdateUserIdentityProfileParams{
		Provider:      provider,
		Issuer:        issuer,
		Subject:       subject,
		Email:         email,
		EmailVerified: emailVerified,
		DisplayName:   displayName,
		AvatarUrl:     avatarURL,
		UpdatedAt:     updatedAt,
	}); err != nil {
		return fmt.Errorf("update user identity profile: %w", err)
	}
	return nil
}

func (r *UserRepo) DeleteIdentityByProvider(ctx context.Context, userID uuid.UUID, provider string) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	affected, err := q.DeleteUserIdentityByProvider(ctx, db.DeleteUserIdentityByProviderParams{
		UserID:   userID,
		Provider: provider,
	})
	if err != nil {
		return 0, fmt.Errorf("delete user identity: %w", err)
	}
	return affected, nil
}
