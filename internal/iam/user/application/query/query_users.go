package query

import (
	"context"
	"strings"

	"github.com/google/uuid"

	userdomain "umami-go/internal/iam/user/domain"
	"umami-go/shared/infrastructure/database"
)

// QueryUsers 承载用户档案与管理面用户列表只读查询，走 RunReadTx。
type QueryUsers struct {
	txMgr database.TransactionManager
	repo  userdomain.Repository
}

func NewQueryUsers(txMgr database.TransactionManager, repo userdomain.Repository) *QueryUsers {
	return &QueryUsers{txMgr: txMgr, repo: repo}
}

func (q *QueryUsers) GetProfile(ctx context.Context, userID uuid.UUID) (userdomain.UserView, error) {
	var out userdomain.UserView
	if err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		u, err := q.repo.FindByID(txCtx, userID)
		if err != nil {
			return err
		}
		idents, err := q.repo.ListIdentitiesByUserID(txCtx, userID)
		if err != nil {
			return err
		}
		view := u.View()
		if len(idents) > 0 {
			views := make([]userdomain.UserIdentityView, 0, len(idents))
			for _, ident := range idents {
				views = append(views, ident.View())
			}
			view.Identities = views
		}
		out = view
		return nil
	}); err != nil {
		return userdomain.UserView{}, err
	}
	return out, nil
}

type ListUsersInput struct {
	Search string
	Limit  int32
	Offset int32
}

type ListUsersOutput struct {
	Items []userdomain.UserView `json:"items"`
	Total int64                 `json:"total"`
}

func (q *QueryUsers) ListUsers(ctx context.Context, in ListUsersInput) (ListUsersOutput, error) {
	limit := in.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	search := strings.TrimSpace(in.Search)

	var out ListUsersOutput
	if err := database.RunReadTx(ctx, q.txMgr, func(txCtx context.Context) error {
		rows, total, err := q.repo.List(txCtx, search, limit, offset)
		if err != nil {
			return err
		}
		items := make([]userdomain.UserView, 0, len(rows))
		for _, u := range rows {
			items = append(items, u.View())
		}
		out = ListUsersOutput{Items: items, Total: total}
		return nil
	}); err != nil {
		return ListUsersOutput{}, err
	}
	return out, nil
}
