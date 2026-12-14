package query

import (
	"context"
	"strings"

	webembeddomain "umami-go/internal/platform/webembed/domain"
	"umami-go/shared/infrastructure/database"
)

// ResolveShareMeta 在只读事务内按公开 share_id 查询页面头部 OG 元数据。
type ResolveShareMeta struct {
	txMgr  database.TransactionManager
	shares webembeddomain.ShareSiteReader
}

func NewResolveShareMeta(txMgr database.TransactionManager, shares webembeddomain.ShareSiteReader) *ResolveShareMeta {
	return &ResolveShareMeta{
		txMgr:  txMgr,
		shares: shares,
	}
}

// Handle 校验公开分享标识格式并在只读事务中解析站点元信息；关闭分享后即时返回 ErrShareNotFound。
func (q *ResolveShareMeta) Handle(ctx context.Context, shareID string) (webembeddomain.ShareMetadata, error) {
	slug := strings.TrimSpace(shareID)
	if slug == "" || len(slug) > 64 {
		return webembeddomain.ShareMetadata{}, webembeddomain.ErrShareNotFound
	}
	var out webembeddomain.ShareMetadata
	err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		meta, findErr := q.shares.FindShareMetadata(txCtx, slug)
		if findErr != nil {
			return findErr
		}
		out = meta
		return nil
	})
	if err != nil {
		return webembeddomain.ShareMetadata{}, err
	}
	return out, nil
}
