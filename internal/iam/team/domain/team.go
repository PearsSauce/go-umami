package domain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Role 定义团队成员的四级 RBAC 角色，与数据库 CHECK 约束严格同源。
type Role string

const (
	RoleOwner    Role = "team-owner"
	RoleManager  Role = "team-manager"
	RoleMember   Role = "team-member"
	RoleViewOnly Role = "team-view-only"
)

var (
	ErrTeamNotFound        = errors.New("team: not found")
	ErrTeamForbidden       = errors.New("team: operation forbidden")
	ErrInvalidTeamName     = errors.New("team: invalid name")
	ErrInvalidTeamRole     = errors.New("team: invalid role")
	ErrMemberAlreadyExists = errors.New("team: user is already a member")
	ErrMemberNotFound      = errors.New("team: member not found")
	ErrLastOwnerProtected  = errors.New("team: cannot remove or demote the last team owner")
	ErrInvalidAccessCode   = errors.New("team: invalid access code")
	ErrTargetUserNotFound  = errors.New("team: target user not found")
)

// Team 为多租户协作团队聚合根。
type Team struct {
	ID         uuid.UUID
	Name       string
	AccessCode string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// TeamMember 表示团队与用户之间的成员关系与 RBAC 角色。
type TeamMember struct {
	ID        uuid.UUID
	TeamID    uuid.UUID
	UserID    uuid.UUID
	Role      Role
	CreatedAt time.Time
}

// TeamMembershipView 表示某个用户所属团队及其自身角色的只读视图。
// AccessCode 仅向 team-owner 与 team-manager 暴露，避免只读成员外泄邀请码。
type TeamMembershipView struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Role       Role      `json:"role"`
	AccessCode string    `json:"access_code,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// TeamAdminView 描述平台管理面全站团队台账项，含所有者、成员数、托管站点数及管理员加入标记。
type TeamAdminView struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	AccessCode       string    `json:"access_code"`
	OwnerUserID      uuid.UUID `json:"owner_user_id,omitempty"`
	OwnerUsername    string    `json:"owner_username,omitempty"`
	OwnerDisplayName string    `json:"owner_display_name,omitempty"`
	MemberCount      int64     `json:"member_count"`
	WebsiteCount     int64     `json:"website_count"`
	MyRole           Role      `json:"my_role,omitempty"`
	IsMember         bool      `json:"is_member"`
	CreatedAt        time.Time `json:"created_at"`
}

// TeamMemberDetail 表示团队成员清单项（由 iam.user 窄口补充用户名、展示名及管理面邮箱）。
type TeamMemberDetail struct {
	ID          uuid.UUID `json:"id"`
	TeamID      uuid.UUID `json:"team_id"`
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name,omitempty"`
	Email       string    `json:"email,omitempty"`
	Role        Role      `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}

// TeamWebsiteItem 描述团队下托管的站点摘要，用于团队详情与平台治理巡检展示。
type TeamWebsiteItem struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Domain           string    `json:"domain"`
	UserID           uuid.UUID `json:"user_id"`
	OwnerUsername    string    `json:"owner_username,omitempty"`
	OwnerDisplayName string    `json:"owner_display_name,omitempty"`
	ShareID          string    `json:"share_id,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// NewTeam 执行纯领域规则校验并构造团队实体；时间点由调用方显式传入（通则 §2.1）。
func NewTeam(id uuid.UUID, name, accessCode string, now time.Time) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return Team{}, ErrInvalidTeamName
	}
	accessCode = strings.TrimSpace(accessCode)
	if accessCode == "" || len(accessCode) > 64 {
		return Team{}, ErrInvalidAccessCode
	}
	return Team{
		ID:         id,
		Name:       name,
		AccessCode: accessCode,
		CreatedAt:  now.UTC(),
		UpdatedAt:  now.UTC(),
	}, nil
}

// ParseRole 校验字符串是否落在合法的四级团队角色枚举内。
func ParseRole(raw string) (Role, error) {
	r := Role(strings.TrimSpace(raw))
	switch r {
	case RoleOwner, RoleManager, RoleMember, RoleViewOnly:
		return r, nil
	default:
		return "", ErrInvalidTeamRole
	}
}

// GenerateAccessCode 使用密码学安全随机数生成 16 位十六进制团队邀请码。
func GenerateAccessCode() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate team access code: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// CanManageTeam 判定角色是否具备管理团队设置、轮换邀请码与邀请成员权限。
func CanManageTeam(actor Role) bool {
	return actor == RoleOwner || actor == RoleManager
}

// CanAssignRole 判定操作者是否可将目标成员设为指定角色，防止 manager 越权提权为 owner。
func CanAssignRole(actor, target Role) bool {
	if _, err := ParseRole(string(target)); err != nil {
		return false
	}
	switch actor {
	case RoleOwner:
		return true
	case RoleManager:
		return target == RoleManager || target == RoleMember || target == RoleViewOnly
	default:
		return false
	}
}

// CanModifyMember 判定操作者是否可调整或移出处于 currentTarget 角色的既有成员。
// 约束：team-manager 只能操作 team-member 与 team-view-only，禁止降级或移出 owner 或同级 manager。
func CanModifyMember(actor, currentTarget Role) bool {
	switch actor {
	case RoleOwner:
		return true
	case RoleManager:
		return currentTarget == RoleMember || currentTarget == RoleViewOnly
	default:
		return false
	}
}

// CanWriteWebsite 判定角色是否可对团队归属站点执行写操作（新建团队站点、开关分享、修改配置）。
func CanWriteWebsite(role Role) bool {
	return role == RoleOwner || role == RoleManager || role == RoleMember
}

// CanReadWebsite 判定角色是否可查看团队归属站点及其全量分析报表。
func CanReadWebsite(role Role) bool {
	_, err := ParseRole(string(role))
	return err == nil
}
