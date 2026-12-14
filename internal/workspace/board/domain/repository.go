package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 workspace.board 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	CreateBoard(ctx context.Context, item Board) (Board, error)
	ListBoardsByWebsite(ctx context.Context, websiteID uuid.UUID) ([]Board, error)
	FindBoardByID(ctx context.Context, websiteID, boardID uuid.UUID) (Board, error)
	UpdateBoard(ctx context.Context, websiteID, boardID uuid.UUID, name, description string, widgets []WidgetConfig, updatedAt time.Time) (Board, error)
	DeleteBoard(ctx context.Context, websiteID, boardID uuid.UUID) (int64, error)
}
