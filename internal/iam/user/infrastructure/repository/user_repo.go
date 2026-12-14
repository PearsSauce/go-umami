package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

func (r *UserRepo) Create(ctx context.Context, u userdomain.User) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	if err := q.CreateUser(ctx, db.CreateUserParams{
		ID:           u.ID,
		Username:     u.Username,
		PasswordHash: u.PasswordHash,
		Role:         u.Role,
		Disabled:     u.Disabled,
		CreatedAt:    u.CreatedAt,
		UpdatedAt:    u.UpdatedAt,
	}); err != nil {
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
	return userdomain.User{
		ID:           row.ID,
		Username:     row.Username,
		PasswordHash: row.PasswordHash,
		Role:         row.Role,
		Disabled:     row.Disabled,
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}, nil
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
	return userdomain.User{
		ID:           row.ID,
		Username:     row.Username,
		PasswordHash: row.PasswordHash,
		Role:         row.Role,
		Disabled:     row.Disabled,
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}, nil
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
		out = append(out, userdomain.User{
			ID:           row.ID,
			Username:     row.Username,
			PasswordHash: row.PasswordHash,
			Role:         row.Role,
			Disabled:     row.Disabled,
			CreatedAt:    row.CreatedAt,
			UpdatedAt:    row.UpdatedAt,
		})
	}
	return out, nil
}
