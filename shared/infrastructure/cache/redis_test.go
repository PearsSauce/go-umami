package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisStore_KVPrefixAndDeleteByPrefix(t *testing.T) {
	mr := miniredis.RunT(t)
	store, err := NewRedisStore("redis://"+mr.Addr()+"/0", "umami-test")
	if err != nil {
		t.Fatalf("new redis store: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	if !store.Enabled() {
		t.Fatalf("expected store enabled")
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("ping failed: %v", err)
	}

	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	if err := SetJSON(ctx, store, "share:slug1:a", sample{Name: "A", Count: 1}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := SetJSON(ctx, store, "share:slug1:b", sample{Name: "B", Count: 2}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := SetJSON(ctx, store, "share:slug2:a", sample{Name: "C", Count: 3}, time.Minute); err != nil {
		t.Fatal(err)
	}

	got, hit, err := GetJSON[sample](ctx, store, "share:slug1:a")
	if err != nil || !hit || got.Name != "A" || got.Count != 1 {
		t.Fatalf("unexpected GetJSON result: got=%+v hit=%v err=%v", got, hit, err)
	}

	if err := store.DeleteByPrefix(ctx, "share:slug1:"); err != nil {
		t.Fatalf("delete by prefix failed: %v", err)
	}
	if _, hit, _ := GetJSON[sample](ctx, store, "share:slug1:a"); hit {
		t.Fatalf("expected share:slug1:a deleted")
	}
	if _, hit, _ := GetJSON[sample](ctx, store, "share:slug1:b"); hit {
		t.Fatalf("expected share:slug1:b deleted")
	}
	if got2, hit2, _ := GetJSON[sample](ctx, store, "share:slug2:a"); !hit2 || got2.Name != "C" {
		t.Fatalf("expected share:slug2:a preserved, got=%+v hit=%v", got2, hit2)
	}
}

func TestRedisStore_TokenBucketQuotaRefillAndDynamicLimit(t *testing.T) {
	mr := miniredis.RunT(t)
	store, err := NewRedisStore("redis://"+mr.Addr()+"/0", "umami-rl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	// 容量 60、每秒补 1 枚。
	ok, retry, err := store.AllowTokenBucket(ctx, "rl:siteA", 60, 1, 50, now)
	if err != nil || !ok || retry != 0 {
		t.Fatalf("expected 50 allowed, got ok=%v retry=%d err=%v", ok, retry, err)
	}
	// 剩余 10 枚，申请 11 枚应被拒绝且不扣减余量。
	ok, retry, err = store.AllowTokenBucket(ctx, "rl:siteA", 60, 1, 11, now)
	if err != nil || ok || retry != 1 {
		t.Fatalf("expected 11 denied with retry=1, got ok=%v retry=%d err=%v", ok, retry, err)
	}
	// 随后申请 10 枚放行。
	ok, _, err = store.AllowTokenBucket(ctx, "rl:siteA", 60, 1, 10, now)
	if err != nil || !ok {
		t.Fatalf("expected remaining 10 allowed, got ok=%v err=%v", ok, err)
	}
	// 推进 2 秒补 2 枚。
	t2 := now.Add(2 * time.Second)
	ok, _, err = store.AllowTokenBucket(ctx, "rl:siteA", 60, 1, 2, t2)
	if err != nil || !ok {
		t.Fatalf("expected 2 refilled after 2s, got ok=%v err=%v", ok, err)
	}
	// 动态调高阈值至 80，同刻立即释放 +20 枚配额。
	ok, _, err = store.AllowTokenBucket(ctx, "rl:siteA", 80, 80.0/60.0, 20, t2)
	if err != nil || !ok {
		t.Fatalf("expected dynamic raise to grant +20 immediately, got ok=%v err=%v", ok, err)
	}
	// 调低至 5 后，立即封顶。
	ok, _, err = store.AllowTokenBucket(ctx, "rl:siteA", 5, 5.0/60.0, 1, t2)
	if err != nil || ok {
		t.Fatalf("expected empty bucket under lowered limit denied, got ok=%v err=%v", ok, err)
	}

	// 断链时返回错误以便调用方透明降级至本地内存实现。
	mr.Close()
	if _, _, err := store.AllowTokenBucket(ctx, "rl:siteA", 60, 1, 1, t2); err == nil {
		t.Fatalf("expected error after redis closed")
	}
}
