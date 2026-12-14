package board

import (
	"go.uber.org/fx"

	boardcmd "umami-go/internal/workspace/board/application/command"
	boardquery "umami-go/internal/workspace/board/application/query"
	boarddomain "umami-go/internal/workspace/board/domain"
	boardrepo "umami-go/internal/workspace/board/infrastructure/repository"
	boardhttp "umami-go/internal/workspace/board/interfaces/http"
)

// Module 是 workspace.board 座唯一允许出现 fx. 的出口（规范 §2.3）。
var Module = fx.Module("workspace.board",
	fx.Provide(
		boardrepo.NewBoardRepo,
		func(r *boardrepo.BoardRepo) boarddomain.Repository { return r },
		boardcmd.NewManageBoards,
		boardquery.NewListBoards,
		boardhttp.NewHandler,
	),
	fx.Invoke((*boardhttp.Handler).RegisterRoutes),
)
