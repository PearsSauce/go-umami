package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrWebsiteForbidden   = errors.New("experience: website access forbidden")
	ErrWebsiteNotFound    = errors.New("experience: website not found")
	ErrChunkNotFound      = errors.New("experience: replay chunk not found")
	ErrSnapshotNotFound   = errors.New("experience: heatmap snapshot not found")
	ErrInvalidObjectKey   = errors.New("experience: object key escapes website boundary")
	ErrIssueNotFound      = errors.New("experience: error issue not found")
	ErrInvalidIssueStatus = errors.New("experience: invalid error issue status")
)

// WebsiteScope 表示经多租户鉴权核验后的站点上下文。
type WebsiteScope struct {
	WebsiteID      uuid.UUID
	ReportTimezone string
}

// WebsiteAccessReader 是 analytics.experience 向 workspace.website 与 iam.team 声明的窄口（通则 §1.8）。
type WebsiteAccessReader interface {
	AuthorizeWebsite(ctx context.Context, principalID, websiteID uuid.UUID) (WebsiteScope, error)
	AuthorizeWebsiteWrite(ctx context.Context, principalID, websiteID uuid.UUID) (WebsiteScope, error)
}

// ErrorIssueStatusWriter 是 analytics.experience 向 ingest.telemetry 声明的状态变更窄口，
// 避免分析域直接写采集域独占表或导入其基础设施包（规范 §2.6）。
type ErrorIssueStatusWriter interface {
	SetIssueStatus(ctx context.Context, websiteID, issueID uuid.UUID, status string) (ErrorIssueItem, error)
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

// ErrorIssueItem 表示按指纹聚类后的错误问题视图。
type ErrorIssueItem struct {
	ID               uuid.UUID `json:"id"`
	WebsiteID        uuid.UUID `json:"website_id"`
	Fingerprint      string    `json:"fingerprint"`
	Name             string    `json:"name"`
	Message          string    `json:"message"`
	NormalizedStack  string    `json:"normalized_stack"`
	Status           string    `json:"status"`
	Occurrences      int64     `json:"occurrences"`
	AffectedSessions int64     `json:"affected_sessions"`
	FirstSeenAt      time.Time `json:"first_seen_at"`
	LastSeenAt       time.Time `json:"last_seen_at"`
	LastURLPath      string    `json:"last_url_path"`
	LastRelease      string    `json:"last_release"`
}

// ErrorEventItem 表示某错误问题下的单次原始异常样本。
type ErrorEventItem struct {
	ID          uuid.UUID       `json:"id"`
	IssueID     uuid.UUID       `json:"issue_id"`
	WebsiteID   uuid.UUID       `json:"website_id"`
	SessionID   uuid.UUID       `json:"session_id"`
	URLPath     string          `json:"url_path"`
	Name        string          `json:"name"`
	Message     string          `json:"message"`
	RawStack    string          `json:"raw_stack"`
	Release     string          `json:"release"`
	Environment string          `json:"environment"`
	Browser     string          `json:"browser"`
	OS          string          `json:"os"`
	Device      string          `json:"device"`
	Metadata    json.RawMessage `json:"metadata"`
	OccurredAt  time.Time       `json:"occurred_at"`
}

// VitalMetricSummary 汇总单类 Core Web Vitals 指标的精确分位数与健康分布。
type VitalMetricSummary struct {
	MetricName            string  `json:"metric_name"`
	Samples               int64   `json:"samples"`
	P50                   float64 `json:"p50"`
	P75                   float64 `json:"p75"`
	P95                   float64 `json:"p95"`
	GoodCount             int64   `json:"good_count"`
	NeedsImprovementCount int64   `json:"needs_improvement_count"`
	PoorCount             int64   `json:"poor_count"`
	GoodRate              float64 `json:"good_rate"`
	P75Rating             string  `json:"p75_rating"`
}

// VitalPathBreakdown 汇总按 URL 路径维度的 Core Web Vitals P75 性能剖析。
type VitalPathBreakdown struct {
	URLPath  string   `json:"url_path"`
	Samples  int64    `json:"samples"`
	LCPP75   *float64 `json:"lcp_p75,omitempty"`
	INPP75   *float64 `json:"inp_p75,omitempty"`
	CLSP75   *float64 `json:"cls_p75,omitempty"`
	FCPP75   *float64 `json:"fcp_p75,omitempty"`
	TTFBP75  *float64 `json:"ttfb_p75,omitempty"`
	PoorRate float64  `json:"poor_rate"`
}

// VitalsReport 汇总站点在指定时间窗内的全部 Core Web Vitals 报表数据。
type VitalsReport struct {
	WebsiteID    uuid.UUID            `json:"website_id"`
	URLPath      string               `json:"url_path,omitempty"`
	TotalSamples int64                `json:"total_samples"`
	Metrics      []VitalMetricSummary `json:"metrics"`
	Paths        []VitalPathBreakdown `json:"paths"`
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

// ValidateIssueStatus 校验错误问题状态流转白名单。
func ValidateIssueStatus(status string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "open", "resolved", "ignored":
		return strings.ToLower(strings.TrimSpace(status)), nil
	default:
		return "", ErrInvalidIssueStatus
	}
}

// ClassifyVitalRating 依据 Core Web Vitals 官方 P75 阈值判定指标健康等级。
func ClassifyVitalRating(metric string, val float64) string {
	switch strings.ToUpper(strings.TrimSpace(metric)) {
	case "LCP":
		if val <= 2500 {
			return "good"
		}
		if val <= 4000 {
			return "needs-improvement"
		}
		return "poor"
	case "INP":
		if val <= 200 {
			return "good"
		}
		if val <= 500 {
			return "needs-improvement"
		}
		return "poor"
	case "CLS":
		if val <= 0.1 {
			return "good"
		}
		if val <= 0.25 {
			return "needs-improvement"
		}
		return "poor"
	case "FCP":
		if val <= 1800 {
			return "good"
		}
		if val <= 3000 {
			return "needs-improvement"
		}
		return "poor"
	case "TTFB":
		if val <= 800 {
			return "good"
		}
		if val <= 1800 {
			return "needs-improvement"
		}
		return "poor"
	default:
		return "needs-improvement"
	}
}

// Repository 定义 analytics.experience 只读仓储契约；所有方法首行必须调用 inTx(ctx)。
type Repository interface {
	ListReplaySessions(ctx context.Context, websiteID uuid.UUID, limit int32) ([]ReplaySessionItem, error)
	ListReplayChunks(ctx context.Context, websiteID, sessionID uuid.UUID) ([]ReplayChunkManifest, error)
	FindReplayChunk(ctx context.Context, websiteID, sessionID, chunkID uuid.UUID) (ReplayChunkManifest, error)
	ListHeatmapURLs(ctx context.Context, websiteID uuid.UUID) ([]string, error)
	ListHeatmapPoints(ctx context.Context, websiteID uuid.UUID, urlPath string, start, end time.Time, limit int32) ([]HeatmapPoint, error)
	FindLatestHeatmapSnapshot(ctx context.Context, websiteID uuid.UUID, urlPath string) (HeatmapSnapshotInfo, error)
	ListErrorIssues(ctx context.Context, websiteID uuid.UUID, status string, start, end time.Time, limit int32) ([]ErrorIssueItem, error)
	ListErrorEvents(ctx context.Context, websiteID, issueID uuid.UUID, limit int32) ([]ErrorEventItem, error)
	GetVitalsSummary(ctx context.Context, websiteID uuid.UUID, urlPath string, start, end time.Time) ([]VitalMetricSummary, error)
	ListVitalsByPath(ctx context.Context, websiteID uuid.UUID, start, end time.Time, limit int32) ([]VitalPathBreakdown, error)
}
