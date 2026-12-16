package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	apikeydomain "umami-go/internal/iam/apikey/domain"
	"umami-go/internal/iam/apikey/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// APIKeyRepo 实现 iam.apikey 仓储接口，首行强制走 inTx(ctx) 事务守卫（规范 §4.2）。
type APIKeyRepo struct{}

func NewAPIKeyRepo() *APIKeyRepo {
	return &APIKeyRepo{}
}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (r *APIKeyRepo) Create(ctx context.Context, key apikeydomain.APIKey) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	var exp pgtype.Timestamptz
	if key.ExpiresAt != nil {
		exp = pgtype.Timestamptz{Time: key.ExpiresAt.UTC(), Valid: true}
	}
	websiteIDs := key.WebsiteIDs
	if websiteIDs == nil {
		websiteIDs = []uuid.UUID{}
	}
	if err := q.CreateAPIKey(ctx, db.CreateAPIKeyParams{
		ID:         key.ID,
		UserID:     key.UserID,
		Name:       key.Name,
		KeyPrefix:  key.KeyPrefix,
		KeyHash:    key.KeyHash,
		Scopes:     key.Scopes,
		WebsiteIds: websiteIDs,
		ExpiresAt:  exp,
		CreatedAt:  key.CreatedAt,
	}); err != nil {
		return fmt.Errorf("insert api key: %w", err)
	}
	return nil
}

func (r *APIKeyRepo) FindActiveByHash(ctx context.Context, keyHash string, now time.Time) (apikeydomain.APIKey, error) {
	q, err := inTx(ctx)
	if err != nil {
		return apikeydomain.APIKey{}, err
	}
	row, err := q.GetActiveAPIKeyByHash(ctx, db.GetActiveAPIKeyByHashParams{
		KeyHash:   keyHash,
		ExpiresAt: pgtype.Timestamptz{Time: now.UTC(), Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apikeydomain.APIKey{}, apikeydomain.ErrKeyInvalid
		}
		return apikeydomain.APIKey{}, fmt.Errorf("select active api key by hash: %w", err)
	}
	return mapKey(row), nil
}

func (r *APIKeyRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]apikeydomain.APIKey, error) {
	q, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListAPIKeysByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	out := make([]apikeydomain.APIKey, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapKey(row))
	}
	return out, nil
}

func (r *APIKeyRepo) Revoke(ctx context.Context, keyID, userID uuid.UUID, revokedAt time.Time) error {
	q, err := inTx(ctx)
	if err != nil {
		return err
	}
	affected, err := q.RevokeAPIKey(ctx, db.RevokeAPIKeyParams{
		ID:        keyID,
		UserID:    userID,
		RevokedAt: pgtype.Timestamptz{Time: revokedAt.UTC(), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("revoke api key: %w", err)
	}
	if affected == 0 {
		return apikeydomain.ErrKeyNotFound
	}
	return nil
}

func mapKey(row db.IamApiKey) apikeydomain.APIKey {
	var exp, rev *time.Time
	if row.ExpiresAt.Valid {
		t := row.ExpiresAt.Time.UTC()
		exp = &t
	}
	if row.RevokedAt.Valid {
		t := row.RevokedAt.Time.UTC()
		rev = &t
	}
	return apikeydomain.APIKey{
		ID:         row.ID,
		UserID:     row.UserID,
		Name:       row.Name,
		KeyPrefix:  row.KeyPrefix,
		KeyHash:    row.KeyHash,
		Scopes:     row.Scopes,
		WebsiteIDs: row.WebsiteIds,
		ExpiresAt:  exp,
		RevokedAt:  rev,
		CreatedAt:  row.CreatedAt,
	}
}
