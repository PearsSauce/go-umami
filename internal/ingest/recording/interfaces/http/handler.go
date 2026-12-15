package http

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	recordingdomain "umami-go/internal/ingest/recording/domain"
	recordingworker "umami-go/internal/ingest/recording/interfaces/worker"
	"umami-go/shared/common/apperr"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/http/response"
)

// Handler 注册泳道 2 公开协议采集入口 POST /api/record（1 MiB 硬限、无同步库事务，规范 §4.3）。
type Handler struct {
	sites recordingdomain.WebsiteLookup
	spool *recordingworker.Spool
}

func NewHandler(sites recordingdomain.WebsiteLookup, spool *recordingworker.Spool) *Handler {
	return &Handler{sites: sites, spool: spool}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: lane2-record
	e.POST("/api/record", h.Record)
}

type recordReq struct {
	Website    string          `json:"website"`
	Kind       string          `json:"kind"`
	SessionID  string          `json:"session_id"`
	ChunkIndex int32           `json:"chunk_index"`
	URL        string          `json:"url"`
	StartedAt  int64           `json:"started_at"`
	EndedAt    int64           `json:"ended_at"`
	Events     json.RawMessage `json:"events"`
	Snapshot   *snapshotReq    `json:"snapshot"`
}

type clickItemReq struct {
	TS        int64   `json:"ts"`
	URL       string  `json:"url"`
	PageW     int32   `json:"pageW"`
	PageH     int32   `json:"pageH"`
	ViewportW int32   `json:"viewportW"`
	ViewportH int32   `json:"viewportH"`
	RX        float64 `json:"rx"`
	RY        float64 `json:"ry"`
	Selector  string  `json:"selector"`
	ElRelX    float64 `json:"elRelX"`
	ElRelY    float64 `json:"elRelY"`
}

type snapshotReq struct {
	URL       string `json:"url"`
	PageW     int32  `json:"pageW"`
	PageH     int32  `json:"pageH"`
	ViewportW int32  `json:"viewportW"`
	ViewportH int32  `json:"viewportH"`
	HTML      string `json:"html"`
}

func (h *Handler) Record(c *echo.Context) error {
	// 严格执行 1 MiB 泳道 2 请求体硬限，防止单请求打爆内存与打包协程。
	rawBody, err := io.ReadAll(io.LimitReader(c.Request().Body, recordingdomain.MaxRecordPayloadBytes+1))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	if len(rawBody) > recordingdomain.MaxRecordPayloadBytes {
		return response.FailErr(c, apperr.WithMessage(apperr.CodeInvalidBody, "录制上报载荷超过 1 MiB 上限", recordingdomain.ErrPayloadTooLarge))
	}

	var req recordReq
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	siteID, err := uuid.Parse(strings.TrimSpace(req.Website))
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	active, err := h.sites.ExistsActive(c.Request().Context(), siteID)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}
	if !active {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, recordingdomain.ErrUnknownWebsite))
	}

	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "replay":
		return h.acceptReplay(c, siteID, req, now)
	case "heatmap":
		return h.acceptHeatmap(c, siteID, req, now)
	case "snapshot":
		return h.acceptSnapshot(c, siteID, req, now)
	default:
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, recordingdomain.ErrInvalidPayload))
	}
}

func (h *Handler) acceptReplay(c *echo.Context, siteID uuid.UUID, req recordReq, now time.Time) error {
	sessID, err := uuid.Parse(strings.TrimSpace(req.SessionID))
	if err != nil {
		sessID = idgen.MustNewV7()
	}
	if len(req.Events) == 0 {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, recordingdomain.ErrInvalidPayload))
	}
	var parsed []json.RawMessage
	if err := json.Unmarshal(req.Events, &parsed); err != nil || len(parsed) == 0 {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}

	startedAt := now
	if req.StartedAt > 0 {
		startedAt = time.UnixMilli(req.StartedAt).UTC()
	}
	endedAt := now
	if req.EndedAt > 0 {
		endedAt = time.UnixMilli(req.EndedAt).UTC()
	}
	if endedAt.Before(startedAt) {
		endedAt = startedAt
	}

	if err := h.spool.EnqueueReplay(recordingdomain.ReplayEnvelope{
		WebsiteID:  siteID,
		SessionID:  sessID,
		ChunkIndex: req.ChunkIndex,
		EntryURL:   recordingdomain.NormalizeURLPath(req.URL),
		EventCount: int32(len(parsed)), //nolint:gosec // 1 MiB 载荷内 JSON 数组长度受硬限保护，远小于 int32 上界。
		StartedAt:  startedAt,
		EndedAt:    endedAt,
		RawEvents:  req.Events,
	}); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
	}

	return response.Success(c, map[string]any{
		"ok":         true,
		"kind":       "replay",
		"session_id": sessID,
		"queued":     len(parsed),
	})
}

func (h *Handler) acceptHeatmap(c *echo.Context, siteID uuid.UUID, req recordReq, now time.Time) error {
	var rawClicks []clickItemReq
	if err := json.Unmarshal(req.Events, &rawClicks); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidBody, err))
	}
	clicks := make([]recordingdomain.HeatmapClick, 0, len(rawClicks))
	for _, rc := range rawClicks {
		ts := now
		if rc.TS > 0 {
			ts = time.UnixMilli(rc.TS).UTC()
		}
		clicks = append(clicks, recordingdomain.HeatmapClick{
			ID:        idgen.MustNewV7(),
			WebsiteID: siteID,
			URLPath:   rc.URL,
			RX:        rc.RX,
			RY:        rc.RY,
			PageW:     rc.PageW,
			PageH:     rc.PageH,
			ViewportW: rc.ViewportW,
			ViewportH: rc.ViewportH,
			Selector:  rc.Selector,
			ElRelX:    rc.ElRelX,
			ElRelY:    rc.ElRelY,
			CreatedAt: ts,
		})
	}
	clean, err := recordingdomain.ClampClickBatch(clicks)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, err))
	}
	if err := h.spool.EnqueueClicks(clean); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
	}
	return response.Success(c, map[string]any{
		"ok":     true,
		"kind":   "heatmap",
		"queued": len(clean),
	})
}

func (h *Handler) acceptSnapshot(c *echo.Context, siteID uuid.UUID, req recordReq, now time.Time) error {
	if req.Snapshot == nil || strings.TrimSpace(req.Snapshot.HTML) == "" || req.Snapshot.PageW <= 0 || req.Snapshot.PageH <= 0 {
		return response.FailErr(c, apperr.New(apperr.CodeInvalidRequest, recordingdomain.ErrInvalidPayload))
	}
	vw := req.Snapshot.ViewportW
	if vw <= 0 {
		vw = req.Snapshot.PageW
	}
	vh := req.Snapshot.ViewportH
	if vh <= 0 {
		vh = req.Snapshot.PageH
	}
	if err := h.spool.EnqueueSnapshot(recordingdomain.HeatmapSnapshotEnvelope{
		WebsiteID:  siteID,
		URLPath:    recordingdomain.NormalizeURLPath(req.Snapshot.URL),
		PageW:      req.Snapshot.PageW,
		PageH:      req.Snapshot.PageH,
		ViewportW:  vw,
		ViewportH:  vh,
		HTML:       req.Snapshot.HTML,
		CapturedAt: now,
	}); err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeServiceUnavailable, err))
	}
	return response.Success(c, map[string]any{
		"ok":     true,
		"kind":   "snapshot",
		"queued": 1,
	})
}
