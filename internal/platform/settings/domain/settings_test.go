package domain

import (
	"testing"
	"time"
)

func TestValidateRuntimeSettingsAndSSRFGuard(t *testing.T) {
	cfg := DefaultRuntimeSettings()
	cfg.AllowedWebhookDomains = []string{"hooks.example.com", "HOOKS.EXAMPLE.COM", "alerts.company.org"}
	clean, err := ValidateRuntimeSettings(cfg)
	if err != nil {
		t.Fatalf("expected valid runtime settings: %v", err)
	}
	if len(clean.AllowedWebhookDomains) != 2 || clean.AllowedWebhookDomains[0] != "hooks.example.com" {
		t.Fatalf("expected deduplicated lowercase domains, got %v", clean.AllowedWebhookDomains)
	}

	for _, badDomain := range []string{"localhost", "127.0.0.1", "169.254.169.254", "internal.local", "not a domain"} {
		bad := DefaultRuntimeSettings()
		bad.AllowedWebhookDomains = []string{badDomain}
		if _, err := ValidateRuntimeSettings(bad); err == nil {
			t.Fatalf("expected SSRF/invalid domain %q to be rejected", badDomain)
		}
	}

	badRet := DefaultRuntimeSettings()
	badRet.DefaultDataRetentionDays = 3
	if _, err := ValidateRuntimeSettings(badRet); err == nil {
		t.Fatal("expected retention <7 days to fail")
	}

	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	clean.SiteName = "青桔统计"
	clean.SiteSubtitle = "隐私优先的自托管分析平台"
	clean.SiteLogoURL = "https://tj.tqq.me/logo.svg"
	clean.SiteFaviconURL = "/favicon.ico"
	clean.SiteURL = "https://tj.tqq.me/"
	clean.FooterCopyright = "© 2026 青桔统计"
	clean.ICPBeian = "粤ICP备2026000001号"
	clean.PublicSecurityBeian = "粤公网安备 44030000000001 号"
	clean.LoginNotice = "请使用青桔通行证登录"
	clean.DefaultTimezone = "Asia/Shanghai"
	clean.OIDCAutoProvision = true
	clean.OIDCDefaultRole = "view-only"

	clean, err = ValidateRuntimeSettings(clean)
	if err != nil {
		t.Fatalf("expected valid extended site settings: %v", err)
	}
	if clean.SiteURL != "https://tj.tqq.me" {
		t.Fatalf("expected trailing slash trimmed from site_url, got %q", clean.SiteURL)
	}

	// 校验 XSS/危险协议 URL、非法时区与非法默认角色均被拒绝。
	for _, badLogo := range []string{"javascript:alert(1)", "data:image/svg+xml;base64,abc", "//evil.com/x.png"} {
		bad := DefaultRuntimeSettings()
		bad.SiteLogoURL = badLogo
		if _, err := ValidateRuntimeSettings(bad); err == nil {
			t.Fatalf("expected unsafe site_logo_url %q to be rejected", badLogo)
		}
	}
	badTZ := DefaultRuntimeSettings()
	badTZ.DefaultTimezone = "Mars/Olympus"
	if _, err := ValidateRuntimeSettings(badTZ); err == nil {
		t.Fatal("expected invalid default_timezone to be rejected")
	}
	badRole := DefaultRuntimeSettings()
	badRole.OIDCDefaultRole = "admin"
	if _, err := ValidateRuntimeSettings(badRole); err == nil {
		t.Fatal("expected admin as oidc_default_role to be rejected")
	}

	rows, err := ToRows(clean, now)
	if err != nil {
		t.Fatal(err)
	}
	merged := MergeRows(rows)
	if merged.DefaultDataRetentionDays != 365 || len(merged.AllowedWebhookDomains) != 2 ||
		merged.SiteName != "青桔统计" || merged.ICPBeian != "粤ICP备2026000001号" ||
		merged.OIDCDefaultRole != "view-only" || merged.SiteURL != "https://tj.tqq.me" {
		t.Fatalf("round-trip merge mismatch: %+v", merged)
	}
	pub := merged.PublicView(false)
	if pub.SiteName != "青桔统计" || pub.DemoMode || pub.ICPBeian != "粤ICP备2026000001号" {
		t.Fatalf("unexpected PublicView: %+v", pub)
	}
}
