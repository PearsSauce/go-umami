package query

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	apikeydomain "umami-go/internal/iam/apikey/domain"
	"umami-go/shared/infrastructure/database"
)

// ListAPIKeys 返回当前用户签发的全部 API Key 元数据（不含散列与明文）。
type ListAPIKeys struct {
	txMgr database.TransactionManager
	repo  apikeydomain.Repository
}

func NewListAPIKeys(txMgr database.TransactionManager, repo apikeydomain.Repository) *ListAPIKeys {
	return &ListAPIKeys{txMgr: txMgr, repo: repo}
}

func (q *ListAPIKeys) Handle(ctx context.Context, userID uuid.UUID) ([]apikeydomain.APIKey, error) {
	var items []apikeydomain.APIKey
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		rows, listErr := q.repo.ListByUser(txCtx, userID)
		if listErr != nil {
			return listErr
		}
		items = rows
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// VerifyAPIKey 在只读事务内按 SHA-256 摘要实时核验 API Key 有效性、过期时间及归属账号启用状态。
// 不加存活缓存，确保吊销或停用账号即刻生效。
type VerifyAPIKey struct {
	txMgr database.TransactionManager
	repo  apikeydomain.Repository
	users apikeydomain.UserStatusReader
}

func NewVerifyAPIKey(txMgr database.TransactionManager, repo apikeydomain.Repository, users apikeydomain.UserStatusReader) *VerifyAPIKey {
	return &VerifyAPIKey{txMgr: txMgr, repo: repo, users: users}
}

func (q *VerifyAPIKey) Handle(ctx context.Context, rawKey string, now time.Time) (apikeydomain.VerifiedKeyPrincipal, error) {
	trimmed := strings.TrimSpace(rawKey)
	if !strings.HasPrefix(trimmed, apikeydomain.KeyPrefixMarker) || len(trimmed) < 20 {
		return apikeydomain.VerifiedKeyPrincipal{}, apikeydomain.ErrKeyInvalid
	}
	keyHash := apikeydomain.HashKey(trimmed)
	var out apikeydomain.VerifiedKeyPrincipal
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		key, err := q.repo.FindActiveByHash(txCtx, keyHash, now)
		if err != nil {
			return err
		}
		role, active, err := q.users.GetActiveUserRole(txCtx, key.UserID)
		if err != nil {
			return err
		}
		if !active {
			return apikeydomain.ErrKeyInvalid
		}
		out = apikeydomain.VerifiedKeyPrincipal{
			KeyID:      key.ID,
			UserID:     key.UserID,
			Role:       role,
			Scopes:     key.Scopes,
			WebsiteIDs: key.WebsiteIDs,
		}
		return nil
	})
	if err != nil {
		return apikeydomain.VerifiedKeyPrincipal{}, err
	}
	return out, nil
}
