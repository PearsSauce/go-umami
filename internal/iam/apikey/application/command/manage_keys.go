package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	apikeydomain "umami-go/internal/iam/apikey/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

type CreateAPIKeyInput struct {
	UserID     uuid.UUID
	Name       string
	Scopes     []string
	WebsiteIDs []uuid.UUID
	ExpiresAt  *time.Time
}

// CreateAPIKey 在单事务内实时核验签发人角色与启用状态后签发高熵 API Key，仅落库 SHA-256 摘要，明文仅本次返回。
type CreateAPIKey struct {
	txMgr database.TransactionManager
	repo  apikeydomain.Repository
	users apikeydomain.UserStatusReader
}

func NewCreateAPIKey(txMgr database.TransactionManager, repo apikeydomain.Repository, users apikeydomain.UserStatusReader) *CreateAPIKey {
	return &CreateAPIKey{txMgr: txMgr, repo: repo, users: users}
}

func (uc *CreateAPIKey) Handle(ctx context.Context, in CreateAPIKeyInput) (apikeydomain.IssuedAPIKey, error) {
	now := time.Now().UTC()
	prefix, rawKey, keyHash, err := apikeydomain.GenerateKey()
	if err != nil {
		return apikeydomain.IssuedAPIKey{}, err
	}

	var key apikeydomain.APIKey
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		role, active, uErr := uc.users.GetActiveUserRole(txCtx, in.UserID)
		if uErr != nil {
			return uErr
		}
		if !active {
			return apikeydomain.ErrKeyInvalid
		}
		name, scopes, websiteIDs, vErr := apikeydomain.ValidateNewKeyForRole(role, in.Name, in.Scopes, in.WebsiteIDs, in.ExpiresAt, now)
		if vErr != nil {
			return vErr
		}
		key = apikeydomain.APIKey{
			ID:         idgen.MustNewV7(),
			UserID:     in.UserID,
			Name:       name,
			KeyPrefix:  prefix,
			KeyHash:    keyHash,
			Scopes:     scopes,
			WebsiteIDs: websiteIDs,
			ExpiresAt:  in.ExpiresAt,
			CreatedAt:  now,
		}
		return uc.repo.Create(txCtx, key)
	}); err != nil {
		return apikeydomain.IssuedAPIKey{}, err
	}
	return apikeydomain.IssuedAPIKey{
		Key:    key,
		RawKey: rawKey,
	}, nil
}

// RevokeAPIKey 即时吊销指定 API Key；鉴权热路径无存活缓存，吊销后下次请求立即失效。
type RevokeAPIKey struct {
	txMgr database.TransactionManager
	repo  apikeydomain.Repository
}

func NewRevokeAPIKey(txMgr database.TransactionManager, repo apikeydomain.Repository) *RevokeAPIKey {
	return &RevokeAPIKey{txMgr: txMgr, repo: repo}
}

func (uc *RevokeAPIKey) Handle(ctx context.Context, userID, keyID uuid.UUID) error {
	now := time.Now().UTC()
	return database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
		return uc.repo.Revoke(txCtx, keyID, userID, now)
	})
}
