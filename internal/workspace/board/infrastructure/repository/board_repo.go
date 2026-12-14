package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	boarddomain "umami-go/internal/workspace/board/domain"
	"umami-go/internal/workspace/board/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// BoardRepo 实现 workspace.board 持久化契约；所有方法首行调用 inTx(ctx)。
type BoardRepo struct{}

func NewBoardRepo() *BoardRepo {
	return &BoardRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *BoardRepo) CreateBoard(ctx context.Context, item boarddomain.Board) (boarddomain.Board, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return boarddomain.Board{}, err
	}
	rawWidgets, err := json.Marshal(item.Widgets)
	if err != nil {
		return boarddomain.Board{}, err
	}
	row, err := db.New(tx).CreateBoard(ctx, db.CreateBoardParams{
		ID:          item.ID,
		WebsiteID:   item.WebsiteID,
		Name:        item.Name,
		Description: item.Description,
		Widgets:     rawWidgets,
		CreatedBy:   item.CreatedBy,
		CreatedAt:   item.CreatedAt.UTC(),
		UpdatedAt:   item.UpdatedAt.UTC(),
	})
	if err != nil {
		return boarddomain.Board{}, err
	}
	return toDomainBoard(row)
}

func (r *BoardRepo) ListBoardsByWebsite(ctx context.Context, websiteID uuid.UUID) ([]boarddomain.Board, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(tx).ListBoardsByWebsite(ctx, websiteID)
	if err != nil {
		return nil, err
	}
	out := make([]boarddomain.Board, 0, len(rows))
	for _, row := range rows {
		b, convErr := toDomainBoard(row)
		if convErr != nil {
			return nil, convErr
		}
		out = append(out, b)
	}
	return out, nil
}

func (r *BoardRepo) FindBoardByID(ctx context.Context, websiteID, boardID uuid.UUID) (boarddomain.Board, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return boarddomain.Board{}, err
	}
	row, err := db.New(tx).FindBoardByID(ctx, db.FindBoardByIDParams{
		WebsiteID: websiteID,
		ID:        boardID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return boarddomain.Board{}, boarddomain.ErrBoardNotFound
		}
		return boarddomain.Board{}, err
	}
	return toDomainBoard(row)
}

func (r *BoardRepo) UpdateBoard(
	ctx context.Context,
	websiteID, boardID uuid.UUID,
	name, description string,
	widgets []boarddomain.WidgetConfig,
	updatedAt time.Time,
) (boarddomain.Board, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return boarddomain.Board{}, err
	}
	rawWidgets, err := json.Marshal(widgets)
	if err != nil {
		return boarddomain.Board{}, err
	}
	row, err := db.New(tx).UpdateBoard(ctx, db.UpdateBoardParams{
		WebsiteID:   websiteID,
		ID:          boardID,
		Name:        name,
		Description: description,
		Widgets:     rawWidgets,
		UpdatedAt:   updatedAt.UTC(),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return boarddomain.Board{}, boarddomain.ErrBoardNotFound
		}
		return boarddomain.Board{}, err
	}
	return toDomainBoard(row)
}

func (r *BoardRepo) DeleteBoard(ctx context.Context, websiteID, boardID uuid.UUID) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return db.New(tx).DeleteBoard(ctx, db.DeleteBoardParams{
		WebsiteID: websiteID,
		ID:        boardID,
	})
}

func toDomainBoard(row db.WorkspaceBoard) (boarddomain.Board, error) {
	widgets := make([]boarddomain.WidgetConfig, 0)
	if len(row.Widgets) > 0 {
		if err := json.Unmarshal(row.Widgets, &widgets); err != nil {
			return boarddomain.Board{}, err
		}
	}
	return boarddomain.Board{
		ID:          row.ID,
		WebsiteID:   row.WebsiteID,
		Name:        row.Name,
		Description: row.Description,
		Widgets:     widgets,
		CreatedBy:   row.CreatedBy,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}, nil
}
