package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	authndomain "umami-go/internal/iam/authn/domain"
)

func TestES256SignVerifyRotateAndNegativeCache(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	resolveHits := 0

	priv1, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewES256Signer("k1", priv1, func(kid string) (*ecdsa.PublicKey, bool) {
		resolveHits++
		return nil, false
	})
	if err != nil {
		t.Fatal(err)
	}

	uid := uuid.New()
	claims := authndomain.TokenClaims{
		SessionNo:   "sess-001",
		PrincipalID: uid,
		ClientID:    "console",
		Role:        "admin",
		IssuedAt:    now.Unix(),
		ExpiresAt:   now.Add(15 * time.Minute).Unix(),
	}

	// 缺失 sid 必须被拒签。
	badClaims := claims
	badClaims.SessionNo = ""
	if _, err := signer.SignAccessToken(badClaims); !errors.Is(err, authndomain.ErrMissingSessionID) {
		t.Fatalf("expected ErrMissingSessionID, got %v", err)
	}

	tok1, err := signer.SignAccessToken(claims)
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	got, err := signer.VerifyAccessToken(tok1, now.Add(time.Minute))
	if err != nil || got.SessionNo != "sess-001" || got.PrincipalID != uid || got.KID != "k1" {
		t.Fatalf("verify failed: got=%+v err=%v", got, err)
	}

	// 轮换至 k2 后，k1 旧票在有效期内仍可验通，k2 新票同样验通。
	priv2, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.RotateKey("k2", priv2); err != nil {
		t.Fatal(err)
	}
	if _, err := signer.VerifyAccessToken(tok1, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("expected k1 token to verify after rotation to k2: %v", err)
	}
	tok2, err := signer.SignAccessToken(claims)
	if err != nil {
		t.Fatal(err)
	}
	got2, err := signer.VerifyAccessToken(tok2, now.Add(2*time.Minute))
	if err != nil || got2.KID != "k2" {
		t.Fatalf("expected k2 token to verify: got=%+v err=%v", got2, err)
	}

	// 过期令牌拒绝。
	if _, err := signer.VerifyAccessToken(tok2, now.Add(16*time.Minute)); !errors.Is(err, authndomain.ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got %v", err)
	}

	// 未知 kid 触发 30 秒负缓存，重复请求不击穿底层解析器。
	_, _ = signer.resolvePublicKey("unknown-kid", now)
	_, _ = signer.resolvePublicKey("unknown-kid", now.Add(10*time.Second))
	if resolveHits != 1 {
		t.Fatalf("expected negative cache hit (1 resolver call), got %d", resolveHits)
	}
	_, _ = signer.resolvePublicKey("unknown-kid", now.Add(31*time.Second))
	if resolveHits != 2 {
		t.Fatalf("expected negative cache expiry after 30s (2 resolver calls), got %d", resolveHits)
	}
}
