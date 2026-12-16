package auth

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestPrincipalWebsiteWhitelistAndAdminAnalyticsInspect(t *testing.T) {
	uid := uuid.New()
	siteA := uuid.New()
	siteB := uuid.New()

	t.Run("regular user api key with website whitelist", func(t *testing.T) {
		p := Principal{
			ID:                uid,
			Role:              "user",
			AuthKind:          "apikey",
			Scopes:            []string{"websites:read", "analytics:read"},
			AllowedWebsiteIDs: []uuid.UUID{siteA},
		}
		ctx := WithPrincipal(context.Background(), p)
		if !IsWebsiteAllowed(ctx, uid, siteA) {
			t.Fatal("expected whitelisted siteA to be allowed")
		}
		if IsWebsiteAllowed(ctx, uid, siteB) {
			t.Fatal("expected non-whitelisted siteB to be rejected")
		}
		if IsAdminInspect(ctx, uid) || IsAdminReadInspect(ctx, uid) || IsAdminAnalyticsKey(ctx, uid) {
			t.Fatal("regular user api key must never gain admin inspect privileges")
		}
	})

	t.Run("admin api key without explicit admin scope stays tenant-scoped", func(t *testing.T) {
		p := Principal{
			ID:       uid,
			Role:     "admin",
			AuthKind: "apikey",
			Scopes:   []string{"websites:read", "analytics:read"},
		}
		ctx := WithPrincipal(context.Background(), p)
		if IsAdminInspect(ctx, uid) || IsAdminReadInspect(ctx, uid) || IsAdminAnalyticsKey(ctx, uid) {
			t.Fatal("admin api key without admin:analytics:read must not inspect other tenants")
		}
		if !IsWebsiteAllowed(ctx, uid, siteB) {
			t.Fatal("empty whitelist should defer to ownership/team check")
		}
	})

	t.Run("admin api key with admin:analytics:read grants read inspect only", func(t *testing.T) {
		p := Principal{
			ID:                uid,
			Role:              "admin",
			AuthKind:          "apikey",
			Scopes:            []string{ScopeAdminAnalyticsRead},
			AllowedWebsiteIDs: []uuid.UUID{siteA},
		}
		ctx := WithPrincipal(context.Background(), p)
		if IsAdminInspect(ctx, uid) {
			t.Fatal("api key must never pass IsAdminInspect (interactive admin only)")
		}
		if !IsAdminReadInspect(ctx, uid) || !IsAdminAnalyticsKey(ctx, uid) {
			t.Fatal("admin api key with admin:analytics:read must pass read-only inspect check")
		}
		if !IsWebsiteAllowed(ctx, uid, siteA) || IsWebsiteAllowed(ctx, uid, siteB) {
			t.Fatal("website whitelist must still intersect with admin:analytics:read")
		}
	})

	t.Run("demoted user loses admin inspect immediately even if old key has scope", func(t *testing.T) {
		p := Principal{
			ID:       uid,
			Role:     "user",
			AuthKind: "apikey",
			Scopes:   []string{ScopeAdminAnalyticsRead},
		}
		ctx := WithPrincipal(context.Background(), p)
		if IsAdminReadInspect(ctx, uid) || IsAdminAnalyticsKey(ctx, uid) {
			t.Fatal("demoted user must not retain admin inspect access")
		}
	})
}
