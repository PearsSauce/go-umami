package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

const (
	DialectPostgres = "postgres"
	DialectMySQL    = "mysql"
)

// SourceSchema 记录启动期动态探测到的源库方言、可用表与列集合，
// 屏蔽原版 Umami v2.0 至 v3.5.1 在 PostgreSQL 与 MySQL 之间的结构演进差异。
type SourceSchema struct {
	Dialect string                     `json:"dialect"`
	Tables  map[string]bool            `json:"-"`
	Columns map[string]map[string]bool `json:"-"`
}

func newSourceSchema(dialect string) SourceSchema {
	return SourceSchema{
		Dialect: dialect,
		Tables:  make(map[string]bool),
		Columns: make(map[string]map[string]bool),
	}
}

func (s SourceSchema) HasTable(name string) bool {
	return s.Tables[strings.ToLower(name)]
}

func (s SourceSchema) HasColumn(table, column string) bool {
	cols, ok := s.Columns[strings.ToLower(table)]
	if !ok {
		return false
	}
	return cols[strings.ToLower(column)]
}

// SchemaFeatures 汇总源库探测到的版本能力摘要，随迁移报告一并输出。
type SchemaFeatures struct {
	Dialect           string   `json:"dialect"`
	DetectedVersion   string   `json:"detected_version"`
	HasVisitID        bool     `json:"has_visit_id"`
	HasUTMColumns     bool     `json:"has_utm_columns"`
	HasRegionColumn   string   `json:"has_region_column"`
	HasCityColumn     bool     `json:"has_city_column"`
	HasEventHostname  bool     `json:"has_event_hostname"`
	HasEventDataTable bool     `json:"has_event_data_table"`
	OptionalTables    []string `json:"optional_tables"`
}

func (s SourceSchema) Features() SchemaFeatures {
	regionCol := ""
	switch {
	case s.HasColumn("session", "region"):
		regionCol = "session.region"
	case s.HasColumn("session", "subdivision1"):
		regionCol = "session.subdivision1"
	}

	optNames := []string{"team", "team_user", "share", "event_data", "link", "pixel", "segment", "board"}
	var present []string
	for _, t := range optNames {
		if s.HasTable(t) {
			present = append(present, t)
		}
	}

	version := "umami-v2-legacy"
	switch {
	case s.HasTable("share") || s.HasTable("link") || s.HasTable("pixel") || s.HasTable("board") || s.HasTable("segment"):
		version = "umami-v3"
	case s.HasColumn("website_event", "utm_source") || s.HasColumn("website_event", "hostname"):
		version = "umami-v2.14+"
	case s.HasColumn("website_event", "visit_id"):
		version = "umami-v2.10+"
	}

	return SchemaFeatures{
		Dialect:           s.Dialect,
		DetectedVersion:   version,
		HasVisitID:        s.HasColumn("website_event", "visit_id"),
		HasUTMColumns:     s.HasColumn("website_event", "utm_source"),
		HasRegionColumn:   regionCol,
		HasCityColumn:     s.HasColumn("session", "city"),
		HasEventHostname:  s.HasColumn("website_event", "hostname"),
		HasEventDataTable: s.HasTable("event_data"),
		OptionalTables:    present,
	}
}

// SourceCounts 记录迁移前源库各业务表的总记录数。
type SourceCounts struct {
	Users       int64
	Teams       int64
	TeamMembers int64
	Websites    int64
	Events      int64
	Links       int64
	Pixels      int64
	Segments    int64
	Boards      int64
}

// EventFilter 定义事件流式迁移与对账的站点及时间窗过滤条件。
type EventFilter struct {
	WebsiteIDs []uuid.UUID
	Since      *time.Time
	Until      *time.Time
}

type SourceUser struct {
	ID          uuid.UUID
	Username    string
	DisplayName string
	RawPassword string
	Role        string
	Disabled    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type SourceTeam struct {
	ID         uuid.UUID
	Name       string
	AccessCode string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type SourceTeamMember struct {
	ID        uuid.UUID
	TeamID    uuid.UUID
	UserID    uuid.UUID
	Role      string
	CreatedAt time.Time
}

type SourceWebsite struct {
	ID        uuid.UUID
	UserID    *uuid.UUID
	TeamID    *uuid.UUID
	Name      string
	Domain    string
	ShareID   string
	ResetAt   *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}

type SourceLink struct {
	ID        uuid.UUID
	Kind      string // "link" | "pixel"
	WebsiteID *uuid.UUID
	UserID    *uuid.UUID
	Name      string
	Slug      string
	TargetURL string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type SourceSegment struct {
	ID         uuid.UUID
	WebsiteID  uuid.UUID
	Kind       string // "segment" | "cohort"
	Name       string
	Parameters json.RawMessage
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type SourceBoard struct {
	ID          uuid.UUID
	WebsiteID   *uuid.UUID
	UserID      *uuid.UUID
	Name        string
	Description string
	Widgets     json.RawMessage
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type SourceEvent struct {
	EventID        uuid.UUID
	WebsiteID      uuid.UUID
	SessionID      uuid.UUID
	VisitID        *uuid.UUID
	CreatedAt      time.Time
	URLPath        string
	URLQuery       string
	ReferrerPath   string
	ReferrerQuery  string
	ReferrerDomain string
	PageTitle      string
	EventType      int16
	EventName      string
	UTMSource      string
	UTMMedium      string
	UTMCampaign    string
	Hostname       string
	Browser        string
	OS             string
	Device         string
	Screen         string
	Language       string
	Country        string
	Region         string
	City           string
	Props          json.RawMessage
}

// WebsiteVerifyStats 表示单站点维度的迁移对账指标。
type WebsiteVerifyStats struct {
	WebsiteID        uuid.UUID `json:"website_id"`
	SourceEvents     int64     `json:"source_events"`
	TargetEvents     int64     `json:"target_events"`
	SourcePageviews  int64     `json:"source_pageviews"`
	TargetPageviews  int64     `json:"target_pageviews"`
	SourceCustom     int64     `json:"source_custom_events"`
	TargetCustom     int64     `json:"target_custom_events"`
	SourceSessions   int64     `json:"source_distinct_sessions"`
	TargetSessions   int64     `json:"target_distinct_sessions"`
	ExactMatch       bool      `json:"exact_match"`
	MismatchReason   string    `json:"mismatch_reason,omitempty"`
}

type VerifyCountRow struct {
	WebsiteID        uuid.UUID
	TotalEvents      int64
	Pageviews        int64
	CustomEvents     int64
	DistinctSessions int64
}

// SourceReader 统一抽象原版 Umami PostgreSQL 与 MySQL/MariaDB 源库只读访问接口。
type SourceReader interface {
	Close()
	Schema() SourceSchema
	CountAll(ctx context.Context, filter EventFilter) (SourceCounts, error)
	ListUsers(ctx context.Context) ([]SourceUser, error)
	ListTeams(ctx context.Context) ([]SourceTeam, error)
	ListTeamMembers(ctx context.Context) ([]SourceTeamMember, error)
	ListWebsites(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceWebsite, error)
	ListLinks(ctx context.Context) ([]SourceLink, error)
	ListSegments(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceSegment, error)
	ListBoards(ctx context.Context) ([]SourceBoard, error)
	ReadEventBatch(ctx context.Context, cursorTime time.Time, cursorID uuid.UUID, limit int, filter EventFilter) ([]SourceEvent, error)
	VerifyWebsiteCounts(ctx context.Context, filter EventFilter) (map[uuid.UUID]VerifyCountRow, error)
}

// detectDialect 根据显式 --source-type 与连接串特征自动识别源库方言。
func detectDialect(sourceType, rawDSN string) (string, error) {
	st := strings.ToLower(strings.TrimSpace(sourceType))
	switch st {
	case "", "auto":
		dsnLower := strings.ToLower(strings.TrimSpace(rawDSN))
		switch {
		case strings.HasPrefix(dsnLower, "mysql://"),
			strings.HasPrefix(dsnLower, "mariadb://"),
			strings.Contains(dsnLower, "@tcp("),
			strings.Contains(dsnLower, "@unix("):
			return DialectMySQL, nil
		default:
			return DialectPostgres, nil
		}
	case "postgres", "postgresql", "pg":
		return DialectPostgres, nil
	case "mysql", "mariadb":
		return DialectMySQL, nil
	default:
		return "", fmt.Errorf("unsupported source-type %q (allowed: auto, postgres, mysql)", sourceType)
	}
}

// openSourceReader 按检测到的方言打开源数据库连接并完成 information_schema 结构探测。
func openSourceReader(ctx context.Context, sourceType, rawDSN string) (SourceReader, error) {
	dialect, err := detectDialect(sourceType, rawDSN)
	if err != nil {
		return nil, err
	}
	switch dialect {
	case DialectPostgres:
		return openPGSourceReader(ctx, rawDSN)
	case DialectMySQL:
		return openMySQLSourceReader(ctx, rawDSN)
	default:
		return nil, fmt.Errorf("unsupported dialect %q", dialect)
	}
}

// normalizeMySQLDSN 将 Prisma 风格 mysql:// URL 或原生 go-sql-driver/mysql DSN 规范化为带 parseTime=true&loc=UTC 的驱动连接串。
func normalizeMySQLDSN(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty mysql dsn")
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "mysql://") || strings.HasPrefix(lower, "mariadb://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("parse mysql url: %w", err)
		}
		dbName := strings.TrimPrefix(u.Path, "/")
		if dbName == "" {
			return "", errors.New("mysql url missing database name in path")
		}
		host := u.Hostname()
		if host == "" {
			host = "127.0.0.1"
		}
		port := u.Port()
		if port == "" {
			port = "3306"
		}
		cfg := mysqldriver.NewConfig()
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(host, port)
		cfg.DBName = dbName
		if u.User != nil {
			cfg.User = u.User.Username()
			if pass, ok := u.User.Password(); ok {
				cfg.Passwd = pass
			}
		}
		cfg.ParseTime = true
		cfg.Loc = time.UTC
		cfg.Params = map[string]string{"charset": "utf8mb4"}

		q := u.Query()
		if sslMode := strings.ToLower(strings.TrimSpace(q.Get("ssl-mode"))); sslMode != "" {
			switch sslMode {
			case "disabled", "false", "0":
				cfg.TLSConfig = "false"
			case "preferred":
				cfg.TLSConfig = "preferred"
			case "required", "verify_ca", "verify_identity", "true", "1":
				cfg.TLSConfig = "true"
			case "skip-verify":
				cfg.TLSConfig = "skip-verify"
			}
		}
		if tlsParam := strings.TrimSpace(q.Get("tls")); tlsParam != "" {
			cfg.TLSConfig = tlsParam
		}
		if sslAccept := strings.ToLower(strings.TrimSpace(q.Get("sslaccept"))); sslAccept != "" && cfg.TLSConfig == "" {
			switch sslAccept {
			case "strict":
				cfg.TLSConfig = "true"
			case "accept_invalid_certs":
				cfg.TLSConfig = "skip-verify"
			}
		}
		return cfg.FormatDSN(), nil
	}

	cfg, err := mysqldriver.ParseDSN(trimmed)
	if err != nil {
		return "", fmt.Errorf("parse native mysql dsn: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	if _, ok := cfg.Params["charset"]; !ok {
		cfg.Params["charset"] = "utf8mb4"
	}
	return cfg.FormatDSN(), nil
}
