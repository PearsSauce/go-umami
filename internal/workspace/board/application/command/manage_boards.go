package command

import (
	"context"
	"time"

	"github.com/google/uuid"

	boarddomain "umami-go/internal/workspace/board/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/database"
)

// ManageBoards 承载自定义看板的创建、布局更新与删除用例（单事务边界，规范 §4.1）。
type ManageBoards struct {
	tx    database.TransactionManager
	perms boarddomain.WebsitePermissionReader
	repo  boarddomain.Repository
}

func NewManageBoards(
	tx database.TransactionManager,
	perms boarddomain.WebsitePermissionReader,
	repo boarddomain.Repository,
) *ManageBoards {
	return &ManageBoards{tx: tx, perms: perms, repo: repo}
}

type CreateBoardInput struct {
	ActorID     uuid.UUID
	WebsiteID   uuid.UUID
	Name        string
	Description string
	Widgets     []boarddomain.WidgetConfig
}

func (c *ManageBoards) HandleCreateBoard(ctx context.Context, in CreateBoardInput) (boarddomain.Board, error) {
	name, err := boarddomain.ValidateName(in.Name)
	if err != nil {
		return boarddomain.Board{}, err
	}
	widgets, err := boarddomain.ValidateWidgets(in.Widgets)
	if err != nil {
		return boarddomain.Board{}, err
	}
	desc := boarddomain.ValidateDescription(in.Description)
	now := time.Now().UTC()

	var created boarddomain.Board
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < boarddomain.AccessWrite {
			return boarddomain.ErrWebsiteForbidden
		}
		item, cErr := c.repo.CreateBoard(txCtx, boarddomain.Board{
			ID:          idgen.MustNewV7(),
			WebsiteID:   in.WebsiteID,
			Name:        name,
			Description: desc,
			Widgets:     widgets,
			CreatedBy:   in.ActorID,
			CreatedAt:   now,
			UpdatedAt:   now,
		})
		if cErr != nil {
			return cErr
		}
		created = item
		return nil
	}); err != nil {
		return boarddomain.Board{}, err
	}
	return created, nil
}

type UpdateBoardInput struct {
	ActorID     uuid.UUID
	WebsiteID   uuid.UUID
	BoardID     uuid.UUID
	Name        *string
	Description *string
	Widgets     *[]boarddomain.WidgetConfig
}

func (c *ManageBoards) HandleUpdateBoard(ctx context.Context, in UpdateBoardInput) (boarddomain.Board, error) {
	var updated boarddomain.Board
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < boarddomain.AccessWrite {
			return boarddomain.ErrWebsiteForbidden
		}
		existing, fErr := c.repo.FindBoardByID(txCtx, in.WebsiteID, in.BoardID)
		if fErr != nil {
			return fErr
		}
		name := existing.Name
		if in.Name != nil {
			v, vErr := boarddomain.ValidateName(*in.Name)
			if vErr != nil {
				return vErr
			}
			name = v
		}
		desc := existing.Description
		if in.Description != nil {
			desc = boarddomain.ValidateDescription(*in.Description)
		}
		widgets := existing.Widgets
		if in.Widgets != nil {
			v, vErr := boarddomain.ValidateWidgets(*in.Widgets)
			if vErr != nil {
				return vErr
			}
			widgets = v
		}
		item, uErr := c.repo.UpdateBoard(txCtx, in.WebsiteID, in.BoardID, name, desc, widgets, time.Now().UTC())
		if uErr != nil {
			return uErr
		}
		updated = item
		return nil
	}); err != nil {
		return boarddomain.Board{}, err
	}
	return updated, nil
}

func (c *ManageBoards) HandleDeleteBoard(ctx context.Context, actorID, websiteID, boardID uuid.UUID) error {
	return database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < boarddomain.AccessWrite {
			return boarddomain.ErrWebsiteForbidden
		}
		affected, dErr := c.repo.DeleteBoard(txCtx, websiteID, boardID)
		if dErr != nil {
			return dErr
		}
		if affected == 0 {
			return boarddomain.ErrBoardNotFound
		}
		return nil
	})
}
