package query

import (
	"context"

	"github.com/google/uuid"

	boarddomain "umami-go/internal/workspace/board/domain"
	"umami-go/shared/infrastructure/database"
)

// ListBoards 承载站点自定义看板列表只读查询用例。
type ListBoards struct {
	tx    database.TransactionManager
	perms boarddomain.WebsitePermissionReader
	repo  boarddomain.Repository
}

func NewListBoards(
	tx database.TransactionManager,
	perms boarddomain.WebsitePermissionReader,
	repo boarddomain.Repository,
) *ListBoards {
	return &ListBoards{tx: tx, perms: perms, repo: repo}
}

func (q *ListBoards) HandleListBoards(ctx context.Context, actorID, websiteID uuid.UUID) ([]boarddomain.Board, error) {
	var items []boarddomain.Board
	if err := database.RunReadTx(ctx, q.tx, func(txCtx context.Context) error {
		level, pErr := q.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < boarddomain.AccessRead {
			return boarddomain.ErrWebsiteForbidden
		}
		rows, lErr := q.repo.ListBoardsByWebsite(txCtx, websiteID)
		if lErr != nil {
			return lErr
		}
		items = rows
		return nil
	}); err != nil {
		return nil, err
	}
	return items, nil
}
