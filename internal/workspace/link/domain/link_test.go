package domain

import "testing"

func TestValidateTargetURLBlocksOpenRedirectAndXSS(t *testing.T) {
	good := []string{
		"https://umami.is/docs?utm_source=newsletter",
		"http://localhost:8080/pricing",
	}
	for _, u := range good {
		if _, err := ValidateTargetURL(KindLink, u); err != nil {
			t.Fatalf("expected %q to pass: %v", u, err)
		}
	}

	bad := []string{
		"",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"//evil.example.com/phish",
		"/relative/only",
		"ftp://files.example.com/a",
		"https:///missing-host",
	}
	for _, u := range bad {
		if _, err := ValidateTargetURL(KindLink, u); err == nil {
			t.Fatalf("expected dangerous target_url %q to be rejected", u)
		}
	}

	got, err := ValidateTargetURL(KindPixel, "javascript:ignored")
	if err != nil || got != "" {
		t.Fatalf("pixel must normalize target_url to empty string, got %q err=%v", got, err)
	}
}

func TestValidateOrGenerateSlugAndGIF(t *testing.T) {
	auto, err := ValidateOrGenerateSlug("")
	if err != nil || len(auto) != 8 {
		t.Fatalf("expected 8-char generated slug, got %q err=%v", auto, err)
	}
	if _, err := ValidateOrGenerateSlug("promo-2026_v1"); err != nil {
		t.Fatalf("expected valid custom slug: %v", err)
	}
	if _, err := ValidateOrGenerateSlug("../escape"); err == nil {
		t.Fatal("expected traversal slug to fail")
	}
	if len(TransparentGIF1x1) != 43 || string(TransparentGIF1x1[:6]) != "GIF89a" {
		t.Fatalf("invalid 1x1 transparent GIF payload: len=%d", len(TransparentGIF1x1))
	}
}
