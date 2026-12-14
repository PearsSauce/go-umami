package domain

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrWebsiteForbidden = errors.New("experience: website access forbidden")
	ErrWebsiteNotFound  = errors.New("experience: website not found")
	ErrChunkNotFound    = errors.New("experience: replay chunk not found")
	ErrSnapshotNotFound = errors.New("experience: heatmap snapshot not found")
	ErrInvalidObjectKey = errors.New("experience: object key escapes website boundary")
)

// WebsiteScope 表示经多租户鉴权核验后的站点上下文。
type WebsiteScope struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
}

// WebsiteAccessReader 是 analytics.experience 向 workspace.website 与 iam.team 声明的窄口（通则 §1.8）。
type WebsiteAccessReader interface {
	AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (WebsiteScope, error)
}

// ReplaySessionItem 表示单条会话录屏清单项。
type ReplaySessionItem struct {
	WebsiteID  uuid.UUID `json:"website_id"`
	SessionID  uuid.UUID `json:"session_id"`
	EntryURL   string    `json:"entry_url"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at"`
	DurationMs int64     `json:"duration_ms"`
	ChunkCount int32     `json:"chunk_count"`
	EventCount int32     `json:"event_count"`
	TotalBytes int64     `json:"total_bytes"`
}

// ReplayChunkManifest 描述单个按站 .pack 分片的索引信息；ObjectKey 不向客户端暴露存储路径。
type ReplayChunkManifest struct {
	ID         uuid.UUID `json:"id"`
	WebsiteID  uuid.UUID `json:"website_id"`
	SessionID  uuid.UUID `json:"session_id"`
	ChunkIndex int32     `json:"chunk_index"`
	ObjectKey  string    `json:"-"`
	ByteOffset int64     `json:"-"`
	ByteLength int64     `json:"byte_length"`
	EventCount int32     `json:"event_count"`
	Encoding   string    `json:"encoding"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at"`
}

// HeatmapPoint 表示热图双策略坐标点击样本（同时携带全页比例与元素锚点相对偏移）。
type HeatmapPoint struct {
	RX        float64 `json:"rx"`
	RY        float64 `json:"ry"`
	PageW     int32   `json:"page_w"`
	PageH     int32   `json:"page_h"`
	ViewportW int32   `json:"viewport_w"`
	ViewportH int32   `json:"viewport_h"`
	Selector  string  `json:"selector"`
	ElRelX    float64 `json:"el_rel_x"`
	ElRelY    float64 `json:"el_rel_y"`
	Clicks    int64   `json:"clicks"`
}

// HeatmapSnapshotInfo 表示某路径最新可用热图快照的几何元数据。
type HeatmapSnapshotInfo struct {
	ID         uuid.UUID `json:"id"`
	URLPath    string    `json:"url_path"`
	PageW      int32     `json:"page_w"`
	PageH      int32     `json:"page_h"`
	ViewportW  int32     `json:"viewport_w"`
	ViewportH  int32     `json:"viewport_h"`
	ObjectKey  string    `json:"-"`
	ByteLength int64     `json:"byte_length"`
	CapturedAt time.Time `json:"captured_at"`
}

// HeatmapQueryResult 汇总指定路径热图坐标点、可用页面列表与最新快照元数据。
type HeatmapQueryResult struct {
	WebsiteID     uuid.UUID            `json:"website_id"`
	URLPath       string               `json:"url_path"`
	AvailableURLs []string             `json:"available_urls"`
	TotalClicks   int64                `json:"total_clicks"`
	Points        []HeatmapPoint       `json:"points"`
	Snapshot      *HeatmapSnapshotInfo `json:"snapshot,omitempty"`
}

// VerifyObjectPrefix 强校对象键归属当前 website_id 前缀且无路径穿越，防止多租户越权读盘（规范 §9.2）。
func VerifyObjectPrefix(kind string, websiteID uuid.UUID, objectKey string) error {
	if objectKey == "" || strings.Contains(objectKey, "..") {
		return ErrInvalidObjectKey
	}
	var expectedPrefix string
	switch kind {
	case "replay":
		expectedPrefix = "replays/raw/" + websiteID.String() + "/"
	case "snapshot":
		expectedPrefix = "heatmaps/snapshots/" + websiteID.String() + "/"
	default:
		return ErrInvalidObjectKey
	}
	if !strings.HasPrefix(objectKey, expectedPrefix) {
		return ErrInvalidObjectKey
	}
	return nil
}

// Repository 定义 analytics.experience 只读仓储契约；所有方法首行必须调用 inTx(ctx)。
type Repository interface {
	ListReplaySessions(ctx context.Context, websiteID uuid.UUID, limit int32) ([]ReplaySessionItem, error)
	ListReplayChunks(ctx context.Context, websiteID, sessionID uuid.UUID) ([]ReplayChunkManifest, error)
	FindReplayChunk(ctx context.Context, websiteID, sessionID, chunkID uuid.UUID) (ReplayChunkManifest, error)
	ListHeatmapURLs(ctx context.Context, websiteID uuid.UUID) ([]string, error)
	ListHeatmapPoints(ctx context.Context, websiteID uuid.UUID, urlPath string, start, end time.Time, limit int32) ([]HeatmapPoint, error)
	FindLatestHeatmapSnapshot(ctx context.Context, websiteID uuid.UUID, urlPath string) (HeatmapSnapshotInfo, error)
}
