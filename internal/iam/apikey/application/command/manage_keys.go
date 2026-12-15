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
	UserID    uuid.UUID
	Name      string
	Scopes    []string
	ExpiresAt *time.Time
}

// CreateAPIKey 在单事务内签发高熵 API Key 并仅落库 SHA-256 摘要，明文仅本次返回。
type CreateAPIKey struct {
	txMgr database.TransactionManager
	repo  apikeydomain.Repository
}

func NewCreateAPIKey(txMgr database.TransactionManager, repo apikeydomain.Repository) *CreateAPIKey {
	return &CreateAPIKey{txMgr: txMgr, repo: repo}
}

func (uc *CreateAPIKey) Handle(ctx context.Context, in CreateAPIKeyInput) (apikeydomain.IssuedAPIKey, error) {
	now := time.Now().UTC()
	name, scopes, err := apikeydomain.ValidateNewKey(in.Name, in.Scopes, in.ExpiresAt, now)
	if err != nil {
		return apikeydomain.IssuedAPIKey{}, err
	}
	prefix, rawKey, keyHash, err := apikeydomain.GenerateKey()
	if err != nil {
		return apikeydomain.IssuedAPIKey{}, err
	}

	key := apikeydomain.APIKey{
		ID:        idgen.MustNewV7(),
		UserID:    in.UserID,
		Name:      name,
		KeyPrefix: prefix,
		KeyHash:   keyHash,
		Scopes:    scopes,
		ExpiresAt: in.ExpiresAt,
		CreatedAt: now,
	}
	if err := database.RunTx(ctx, uc.txMgr, func(txCtx context.Context) error {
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
