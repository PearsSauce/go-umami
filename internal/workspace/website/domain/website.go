package domain

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrWebsiteNotFound   = errors.New("website: not found")
	ErrWebsiteForbidden  = errors.New("website: forbidden")
	ErrInvalidName       = errors.New("website: invalid name")
	ErrInvalidDomain     = errors.New("website: invalid domain")
	ErrInvalidTimezone   = errors.New("website: invalid report_timezone")
	ErrInvalidTargetUser = errors.New("website: target user not found or disabled")
	ErrInvalidTargetTeam = errors.New("website: target team not found")
)

// Website 为被分析站点聚合根。
// ReportTimezone 决定站点主报表日/月精确 UV 位图的自然日边界（含夏令时切分）。
type Website struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	TeamID           *uuid.UUID
	Name             string
	Domain           string
	ShareID          string
	ReportTimezone   string
	ResetAt          *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
	OwnerUsername    string `json:"owner_username,omitempty"`
	OwnerDisplayName string `json:"owner_display_name,omitempty"`
	OwnerEmail       string `json:"owner_email,omitempty"`
	TeamName         string `json:"team_name,omitempty"`
}

// WebsiteLifecycle 描述站点包含软删除与数据重置在内的底层生命周期状态，
// 仅供内部采集落库过滤与异步汇总隔离使用，不面向普通业务读取暴露已删站点。
type WebsiteLifecycle struct {
	ID             uuid.UUID
	ReportTimezone string
	ResetAt        *time.Time
	DeletedAt      *time.Time
}

// IsActive 判断站点当前是否处于未软删除的有效状态。
func (l WebsiteLifecycle) IsActive() bool {
	return l.DeletedAt == nil
}

// ValidateFields 在领域层执行站点名称、域名与主报表时区的纯判据校验（通则 §2.1）。
func ValidateFields(name, domain, reportTZ string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	domain = strings.TrimSpace(domain)
	reportTZ = strings.TrimSpace(reportTZ)
	if name == "" || len(name) > 100 {
		return "", "", "", ErrInvalidName
	}
	if domain == "" || len(domain) > 500 || strings.ContainsAny(domain, " \t\r\n") {
		return "", "", "", ErrInvalidDomain
	}
	if reportTZ == "" {
		reportTZ = "UTC"
	}
	if _, err := time.LoadLocation(reportTZ); err != nil {
		return "", "", "", ErrInvalidTimezone
	}
	return name, domain, reportTZ, nil
}

// NewWebsite 在领域层执行纯判据校验；时间点由调用方显式传入（通则 §2.1）。
func NewWebsite(id, userID uuid.UUID, teamID *uuid.UUID, name, domain, reportTZ string, now time.Time) (Website, error) {
	cleanName, cleanDomain, cleanTZ, err := ValidateFields(name, domain, reportTZ)
	if err != nil {
		return Website{}, err
	}
	return Website{
		ID:             id,
		UserID:         userID,
		TeamID:         teamID,
		Name:           cleanName,
		Domain:         cleanDomain,
		ReportTimezone: cleanTZ,
		CreatedAt:      now.UTC(),
		UpdatedAt:      now.UTC(),
	}, nil
}
