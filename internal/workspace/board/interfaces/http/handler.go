package http

import (
	"errors"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	boardcmd "umami-go/internal/workspace/board/application/command"
	boardquery "umami-go/internal/workspace/board/application/query"
	boarddomain "umami-go/internal/workspace/board/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/auth"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册 /v1/workspace/board/me 自定义看板客户面管理端点（四层同形，规范 §2.5）。
type Handler struct {
	manage *boardcmd.ManageBoards
	list   *boardquery.ListBoards
	authMW echo.MiddlewareFunc
}

func NewHandler(
	manage *boardcmd.ManageBoards,
	list *boardquery.ListBoards,
	authMW echo.MiddlewareFunc,
) *Handler {
	return &Handler{manage: manage, list: list, authMW: authMW}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// perm: me.workspace.board.read
	e.GET("/v1/workspace/board/me/:website_id", h.ListBoards, h.authMW)
	// perm: me.workspace.board.write
	e.POST("/v1/workspace/board/me/:website_id", h.CreateBoard, h.authMW)
	// perm: me.workspace.board.write
	e.PATCH("/v1/workspace/board/me/:website_id/:board_id", h.UpdateBoard, h.authMW)
	// perm: me.workspace.board.write
	e.DELETE("/v1/workspace/board/me/:website_id/:board_id", h.DeleteBoard, h.authMW)
}

func (h *Handler) ListBoards(c *echo.Context) error {
	principal, siteID, err := parseBoardAuth(c, "websites:read")
	if err != nil {
		return response.FailErr(c, err)
	}
	items, err := h.list.HandleListBoards(c.Request().Context(), principal.ID, siteID)
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{
		"items":   items,
		"catalog": boarddomain.WidgetCatalog,
	})
}

type createBoardReq struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Widgets     []boarddomain.WidgetConfig `json:"widgets"`
}

func (h *Handler) CreateBoard(c *echo.Context) error {
	principal, siteID, err := parseBoardAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	var req createBoardReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	item, err := h.manage.HandleCreateBoard(c.Request().Context(), boardcmd.CreateBoardInput{
		ActorID:     principal.ID,
		WebsiteID:   siteID,
		Name:        req.Name,
		Description: req.Description,
		Widgets:     req.Widgets,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, item)
}

type updateBoardReq struct {
	Name        *string                     `json:"name"`
	Description *string                     `json:"description"`
	Widgets     *[]boarddomain.WidgetConfig `json:"widgets"`
}

func (h *Handler) UpdateBoard(c *echo.Context) error {
	principal, siteID, err := parseBoardAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	boardID, err := uuid.Parse(c.Param("board_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	var req updateBoardReq
	if err := c.Bind(&req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	item, err := h.manage.HandleUpdateBoard(c.Request().Context(), boardcmd.UpdateBoardInput{
		ActorID:     principal.ID,
		WebsiteID:   siteID,
		BoardID:     boardID,
		Name:        req.Name,
		Description: req.Description,
		Widgets:     req.Widgets,
	})
	if err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, item)
}

func (h *Handler) DeleteBoard(c *echo.Context) error {
	principal, siteID, err := parseBoardAuth(c, "websites:write")
	if err != nil {
		return response.FailErr(c, err)
	}
	boardID, err := uuid.Parse(c.Param("board_id"))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.manage.HandleDeleteBoard(c.Request().Context(), principal.ID, siteID, boardID); err != nil {
		return response.FailErr(c, mapError(err))
	}
	return response.Success(c, map[string]any{"ok": true})
}

func parseBoardAuth(c *echo.Context, scope string) (auth.Principal, uuid.UUID, error) {
	principal, ok := auth.PrincipalFromContext(c)
	if !ok {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeUnauthorized, nil)
	}
	if !principal.HasScope(scope) {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeForbidden, nil)
	}
	siteID, err := uuid.Parse(c.Param("website_id"))
	if err != nil {
		return auth.Principal{}, uuid.Nil, apperr.New(apperr.CodeInvalidRequest, err)
	}
	return principal, siteID, nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, boarddomain.ErrWebsiteForbidden):
		return apperr.New(apperr.CodeForbidden, err)
	case errors.Is(err, boarddomain.ErrWebsiteNotFound), errors.Is(err, boarddomain.ErrBoardNotFound):
		return apperr.New(apperr.CodeNotFound, err)
	case errors.Is(err, boarddomain.ErrInvalidName), errors.Is(err, boarddomain.ErrInvalidWidgets):
		return apperr.New(apperr.CodeInvalidRequest, err)
	default:
		return apperr.New(apperr.CodeInternal, err)
	}
}
