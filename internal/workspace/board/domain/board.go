package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	// MaxWidgetsPerBoard 约束单张看板最多配置 18 个组件，与规范 §2.1 对齐。
	MaxWidgetsPerBoard  = 18
	maxWidgetConfigSize = 4096
)

var (
	ErrWebsiteNotFound  = errors.New("board: website not found")
	ErrWebsiteForbidden = errors.New("board: website access forbidden")
	ErrBoardNotFound    = errors.New("board: board not found")
	ErrInvalidName      = errors.New("board: invalid name")
	ErrInvalidWidgets   = errors.New("board: invalid widget layout or unsupported widget type")
)

// AccessLevel 描述当前操作者对目标站点的权限等级。
type AccessLevel int

const (
	AccessNone AccessLevel = iota
	AccessRead
	AccessWrite
)

// WidgetTypeSpec 定义看板组件目录中的单个受支持组件。
type WidgetTypeSpec struct {
	Type           string `json:"type"`
	Label          string `json:"label"`
	Category       string `json:"category"`
	DefaultColSpan int    `json:"default_col_span"`
}

// WidgetCatalog 为 Umami 18 类看板组件的单一真源目录（规范 §2.1）。
var WidgetCatalog = []WidgetTypeSpec{
	{Type: "kpi_stats", Label: "核心概览 KPI（UV / PV / 事件）", Category: "overview", DefaultColSpan: 12},
	{Type: "pv_uv_timeseries", Label: "按日 PV / 精确 UV 时序图", Category: "overview", DefaultColSpan: 8},
	{Type: "realtime_active", Label: "近 30 分钟实时活跃访客", Category: "overview", DefaultColSpan: 4},
	{Type: "top_pages", Label: "热门页面路径排行", Category: "dimensions", DefaultColSpan: 6},
	{Type: "top_referrers", Label: "来源域名排行", Category: "dimensions", DefaultColSpan: 6},
	{Type: "top_browsers", Label: "浏览器分布", Category: "dimensions", DefaultColSpan: 4},
	{Type: "top_os", Label: "操作系统分布", Category: "dimensions", DefaultColSpan: 4},
	{Type: "top_devices", Label: "设备类型分布", Category: "dimensions", DefaultColSpan: 4},
	{Type: "top_countries", Label: "国家/地区分布", Category: "dimensions", DefaultColSpan: 6},
	{Type: "top_utm", Label: "UTM 渠道来源排行", Category: "dimensions", DefaultColSpan: 6},
	{Type: "custom_events", Label: "自定义事件排行", Category: "dimensions", DefaultColSpan: 6},
	{Type: "funnel_summary", Label: "转化漏斗摘要", Category: "reports", DefaultColSpan: 6},
	{Type: "retention_cohort", Label: "全时区精确留存矩阵", Category: "reports", DefaultColSpan: 6},
	{Type: "attribution_model", Label: "渠道归因对比", Category: "reports", DefaultColSpan: 6},
	{Type: "replay_sessions", Label: "最近录屏会话", Category: "experience", DefaultColSpan: 6},
	{Type: "heatmap_clicks", Label: "页面点击热图摘要", Category: "experience", DefaultColSpan: 6},
	{Type: "error_issues", Label: "活跃前端错误问题", Category: "experience", DefaultColSpan: 6},
	{Type: "web_vitals", Label: "Core Web Vitals 健康分位", Category: "experience", DefaultColSpan: 6},
}

var allowedWidgetTypes = func() map[string]WidgetTypeSpec {
	m := make(map[string]WidgetTypeSpec, len(WidgetCatalog))
	for _, spec := range WidgetCatalog {
		m[spec.Type] = spec
	}
	return m
}()

// WidgetConfig 表示看板网格中的单个组件实例。
type WidgetConfig struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Title   string          `json:"title"`
	ColSpan int             `json:"col_span"`
	RowSpan int             `json:"row_span"`
	Config  json.RawMessage `json:"config,omitempty"`
}

// Board 表示站点下的自定义看板聚合根。
type Board struct {
	ID          uuid.UUID      `json:"id"`
	WebsiteID   uuid.UUID      `json:"website_id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Widgets     []WidgetConfig `json:"widgets"`
	CreatedBy   uuid.UUID      `json:"created_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// ValidateName 校验看板名称。
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 120 {
		return "", ErrInvalidName
	}
	return name, nil
}

// ValidateDescription 规范化可选看板说明。
func ValidateDescription(raw string) string {
	desc := strings.TrimSpace(raw)
	if len(desc) > 500 {
		return desc[:500]
	}
	return desc
}

// ValidateWidgets 严格校验 18 类组件白名单、布局跨度与唯一 ID，拒绝非法结构污染 JSONB。
func ValidateWidgets(raw []WidgetConfig) ([]WidgetConfig, error) {
	if len(raw) > MaxWidgetsPerBoard {
		return nil, ErrInvalidWidgets
	}
	seenID := make(map[string]bool, len(raw))
	out := make([]WidgetConfig, 0, len(raw))
	for _, w := range raw {
		spec, ok := allowedWidgetTypes[strings.TrimSpace(w.Type)]
		if !ok {
			return nil, ErrInvalidWidgets
		}
		id := strings.TrimSpace(w.ID)
		if id == "" {
			id = "w_" + idgen.MustNewV7().String()
		}
		if len(id) > 64 || seenID[id] {
			return nil, ErrInvalidWidgets
		}
		seenID[id] = true

		title := strings.TrimSpace(w.Title)
		if title == "" {
			title = spec.Label
		}
		if len(title) > 120 {
			title = title[:120]
		}
		colSpan := w.ColSpan
		if colSpan == 0 {
			colSpan = spec.DefaultColSpan
		}
		if colSpan < 1 || colSpan > 12 {
			return nil, ErrInvalidWidgets
		}
		rowSpan := w.RowSpan
		if rowSpan == 0 {
			rowSpan = 1
		}
		if rowSpan < 1 || rowSpan > 4 {
			return nil, ErrInvalidWidgets
		}
		cfg := json.RawMessage(`{}`)
		if len(w.Config) > 0 {
			if len(w.Config) > maxWidgetConfigSize || !json.Valid(w.Config) {
				return nil, ErrInvalidWidgets
			}
			cfg = append(json.RawMessage(nil), w.Config...)
		}
		out = append(out, WidgetConfig{
			ID:      id,
			Type:    spec.Type,
			Title:   title,
			ColSpan: colSpan,
			RowSpan: rowSpan,
			Config:  cfg,
		})
	}
	return out, nil
}
