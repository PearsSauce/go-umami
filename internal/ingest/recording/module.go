package recording

import (
	"context"
	"time"

	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	recordingcmd "umami-go/internal/ingest/recording/application/command"
	recordingdomain "umami-go/internal/ingest/recording/domain"
	recordingrepo "umami-go/internal/ingest/recording/infrastructure/repository"
	recordinghttp "umami-go/internal/ingest/recording/interfaces/http"
	recordingworker "umami-go/internal/ingest/recording/interfaces/worker"
)

// Module 暴露 ingest.recording 泳道 2 座唯一装配出口（通则 §1.4）。
var Module = fx.Module("ingest.recording",
	fx.Provide(
		recordingrepo.NewRecordingRepo,
		func(r *recordingrepo.RecordingRepo) recordingdomain.Repository { return r },
		func(r *recordingrepo.RecordingRepo) recordingdomain.RecordingPurger { return r },
		recordingcmd.NewFlushRecording,
		func(flusher *recordingcmd.FlushRecording) *recordingworker.Spool {
			return recordingworker.NewSpool(flusher, 500*time.Millisecond)
		},
		recordinghttp.NewHandler,
	),
	fx.Invoke(func(e *echo.Echo, h *recordinghttp.Handler) {
		h.RegisterRoutes(e)
	}),
	fx.Invoke(func(lc fx.Lifecycle, spool *recordingworker.Spool) {
		lc.Append(fx.Hook{
			OnStart: func(context.Context) error {
				spool.Start()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				spool.Stop(ctx)
				return nil
			},
		})
	}),
)
