package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Kind 定义分段资产分类白名单（segment 保存筛选器 / cohort 访客分群定义）。
type Kind string

const (
	KindSegment Kind = "segment"
	KindCohort  Kind = "cohort"
)

var (
	ErrSegmentNotFound    = errors.New("segment: not found")
	ErrAnnotationNotFound = errors.New("annotation: not found")
	ErrWebsiteForbidden   = errors.New("segment: website access forbidden")
	ErrInvalidKind        = errors.New("segment: kind must be segment or cohort")
	ErrInvalidName        = errors.New("segment: invalid name")
	ErrInvalidParameters  = errors.New("segment: invalid filter parameters")
	ErrInvalidDate        = errors.New("annotation: invalid event_date (expected YYYY-MM-DD)")
	ErrInvalidTitle       = errors.New("annotation: invalid title")
)

var allowedColumns = map[string]bool{
	"browser":         true,
	"os":              true,
	"device":          true,
	"country":         true,
	"referrer_domain": true,
	"url_path":        true,
	"utm_source":      true,
	"event_name":      true,
}

var allowedOps = map[string]bool{
	"eq":    true,
	"neq":   true,
	"regex": true,
}

var nestedQuantifierRe = regexp.MustCompile(`\([^)]*[+*][^)]*\)[+*?]`)

// FilterRule 为分段/分群内单条白名单筛选规则。
type FilterRule struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value"`
}

// SegmentParameters 为保存的分段/分群结构化载荷（落库 JSONB）。
type SegmentParameters struct {
	Filters       []FilterRule `json:"filters"`
	DateRangeDays int          `json:"date_range_days,omitempty"`
}

// Segment 为保存的筛选分段或 Cohort 聚合根。
type Segment struct {
	ID         uuid.UUID       `json:"id"`
	WebsiteID  uuid.UUID       `json:"website_id"`
	CreatedBy  uuid.UUID       `json:"created_by"`
	Kind       Kind            `json:"kind"`
	Name       string          `json:"name"`
	Parameters json.RawMessage `json:"parameters"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// Annotation 为站点时间线事件标注（版本发布、投放启动、故障复盘等节点标记）。
type Annotation struct {
	ID        uuid.UUID `json:"id"`
	WebsiteID uuid.UUID `json:"website_id"`
	CreatedBy uuid.UUID `json:"created_by"`
	EventDate string    `json:"event_date"`
	Title     string    `json:"title"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ParseKind 校验可选分类筛选；空串表示不过滤。
func ParseKind(raw string, allowEmpty bool) (Kind, error) {
	k := Kind(strings.TrimSpace(raw))
	if k == "" && allowEmpty {
		return "", nil
	}
	if k != KindSegment && k != KindCohort {
		return "", ErrInvalidKind
	}
	return k, nil
}

// NewSegment 执行白名单列/算子与 RE2 安全校验并构造规范 JSONB 分段实体。
func NewSegment(
	id, websiteID, createdBy uuid.UUID,
	kind Kind,
	name string,
	params SegmentParameters,
	now time.Time,
) (Segment, error) {
	if _, err := ParseKind(string(kind), false); err != nil {
		return Segment{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return Segment{}, ErrInvalidName
	}
	if len(params.Filters) == 0 || len(params.Filters) > 12 {
		return Segment{}, fmt.Errorf("%w: filters must contain 1..12 rules", ErrInvalidParameters)
	}
	if params.DateRangeDays < 0 || params.DateRangeDays > 365 {
		return Segment{}, fmt.Errorf("%w: date_range_days must be 0..365", ErrInvalidParameters)
	}
	cleanFilters := make([]FilterRule, 0, len(params.Filters))
	for _, f := range params.Filters {
		col := strings.TrimSpace(strings.ToLower(f.Column))
		op := strings.TrimSpace(strings.ToLower(f.Op))
		val := strings.TrimSpace(f.Value)
		if !allowedColumns[col] || !allowedOps[op] || val == "" || len(val) > 256 {
			return Segment{}, fmt.Errorf("%w: unsupported rule (%s %s)", ErrInvalidParameters, col, op)
		}
		if op == "regex" {
			if len(val) > 128 || nestedQuantifierRe.MatchString(val) {
				return Segment{}, fmt.Errorf("%w: unsafe regex pattern", ErrInvalidParameters)
			}
			if _, err := regexp.Compile(val); err != nil {
				return Segment{}, fmt.Errorf("%w: invalid regex: %w", ErrInvalidParameters, err)
			}
		}
		cleanFilters = append(cleanFilters, FilterRule{Column: col, Op: op, Value: val})
	}
	rawParams, err := json.Marshal(SegmentParameters{
		Filters:       cleanFilters,
		DateRangeDays: params.DateRangeDays,
	})
	if err != nil {
		return Segment{}, fmt.Errorf("marshal segment parameters: %w", err)
	}
	return Segment{
		ID:         id,
		WebsiteID:  websiteID,
		CreatedBy:  createdBy,
		Kind:       kind,
		Name:       name,
		Parameters: rawParams,
		CreatedAt:  now.UTC(),
		UpdatedAt:  now.UTC(),
	}, nil
}

// NewAnnotation 校验日期格式（YYYY-MM-DD）与标题长度，构造时间线标注实体。
func NewAnnotation(
	id, websiteID, createdBy uuid.UUID,
	eventDate, title, note string,
	now time.Time,
) (Annotation, time.Time, error) {
	parsedDate, err := time.Parse("2006-01-02", strings.TrimSpace(eventDate))
	if err != nil {
		return Annotation{}, time.Time{}, ErrInvalidDate
	}
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 120 {
		return Annotation{}, time.Time{}, ErrInvalidTitle
	}
	note = strings.TrimSpace(note)
	if len(note) > 2000 {
		note = note[:2000]
	}
	return Annotation{
		ID:        id,
		WebsiteID: websiteID,
		CreatedBy: createdBy,
		EventDate: parsedDate.Format("2006-01-02"),
		Title:     title,
		Note:      note,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}, parsedDate.UTC(), nil
}
