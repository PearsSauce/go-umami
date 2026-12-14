package domain_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"umami-go/internal/iam/team/domain"
)

func TestTeamRBACMatrix(t *testing.T) {
	if !domain.CanManageTeam(domain.RoleOwner) || !domain.CanManageTeam(domain.RoleManager) {
		t.Fatal("owner and manager must be allowed to manage team")
	}
	if domain.CanManageTeam(domain.RoleMember) || domain.CanManageTeam(domain.RoleViewOnly) {
		t.Fatal("member and view-only must not manage team")
	}

	// manager 禁止将任何人提权为 team-owner，也禁止修改 owner/manager 成员。
	if domain.CanAssignRole(domain.RoleManager, domain.RoleOwner) {
		t.Fatal("manager must not assign team-owner role")
	}
	if !domain.CanAssignRole(domain.RoleManager, domain.RoleMember) || !domain.CanAssignRole(domain.RoleManager, domain.RoleViewOnly) {
		t.Fatal("manager must be able to assign member and view-only roles")
	}
	if domain.CanModifyMember(domain.RoleManager, domain.RoleOwner) || domain.CanModifyMember(domain.RoleManager, domain.RoleManager) {
		t.Fatal("manager must not modify owner or peer manager")
	}
	if !domain.CanModifyMember(domain.RoleOwner, domain.RoleManager) {
		t.Fatal("owner must be able to modify manager")
	}

	// 站点读写权限判定：view-only 只读不写，其余三级可写。
	for _, r := range []domain.Role{domain.RoleOwner, domain.RoleManager, domain.RoleMember} {
		if !domain.CanWriteWebsite(r) || !domain.CanReadWebsite(r) {
			t.Fatalf("role %s must have website read and write access", r)
		}
	}
	if domain.CanWriteWebsite(domain.RoleViewOnly) || !domain.CanReadWebsite(domain.RoleViewOnly) {
		t.Fatal("team-view-only must have read-only website access")
	}
}

func TestNewTeamValidation(t *testing.T) {
	if _, err := domain.NewTeam(uuid.New(), "   ", "code123", time.Now()); err == nil {
		t.Fatal("expected error for blank team name")
	}
	if _, err := domain.NewTeam(uuid.New(), "Core Analytics", "", time.Now()); err == nil {
		t.Fatal("expected error for blank access code")
	}
	team, err := domain.NewTeam(uuid.New(), "Core Analytics", "abc12345", time.Now())
	if err != nil || team.Name != "Core Analytics" {
		t.Fatalf("unexpected result: %+v err=%v", team, err)
	}
}
