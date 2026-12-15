package geoip

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"umami-go/shared/infrastructure/cache"
)

func TestIPLocationResolverLookupCacheAndSingleflight(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		ip := r.URL.Query().Get("ip")
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		switch ip {
		case "223.5.5.5":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    200,
				"message": "ok",
				"data": map[string]any{
					"ip":          "223.5.5.5",
					"alpha2_code": "CN",
					"province":    "浙江",
					"city":        "杭州",
					"longitude":   "120.153576",
					"latitude":    "30.287459",
				},
			})
		case "8.8.8.8":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    200,
				"message": "ok",
				"data": map[string]any{
					"ip":          "8.8.8.8",
					"alpha2_code": "US",
					"province":    "California",
					"city":        "Mountain View",
					"longitude":   "-122.083847",
					"latitude":    "37.386051",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	resolver := NewIPLocationResolver(srv.URL, time.Second)

	// 1. 并发 10 路请求同一公网 IP 时，singleflight 应合并为单次上游调用并命中缓存。
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			loc := resolver.Lookup(context.Background(), "223.5.5.5")
			if loc.Country != "CN" || loc.Region != "浙江" || loc.City != "杭州" {
				t.Errorf("unexpected CN geo result: %+v", loc)
			}
			if loc.Latitude == nil || loc.Longitude == nil || *loc.Latitude < 30 || *loc.Longitude < 120 {
				t.Errorf("expected valid Hangzhou coords, got lat=%v lng=%v", loc.Latitude, loc.Longitude)
			}
		}()
	}
	wg.Wait()

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 outbound call via singleflight+cache, got %d", got)
	}

	// 2. 再次查询同一 IP 直接命中内存缓存，不新增上游请求。
	cached := resolver.Lookup(context.Background(), "223.5.5.5")
	if cached.City != "杭州" || hits.Load() != 1 {
		t.Fatalf("cache miss on repeated IP lookup: loc=%+v hits=%d", cached, hits.Load())
	}

	// 3. 美国 IP 解析验证负经度与英文州名。
	us := resolver.Lookup(context.Background(), "8.8.8.8")
	if us.Country != "US" || us.Region != "California" || us.City != "Mountain View" {
		t.Fatalf("unexpected US geo result: %+v", us)
	}
	if us.Longitude == nil || *us.Longitude > -120 {
		t.Fatalf("expected negative US longitude, got %v", us.Longitude)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("expected 2 total outbound calls, got %d", got)
	}
}

func TestIPLocationResolverSkipsNonPublicAndDegradesGracefully(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	resolver := NewIPLocationResolver(srv.URL, 60*time.Millisecond)

	for _, ip := range []string{"", "127.0.0.1", "::1", "10.0.0.5", "192.168.1.10", "172.16.0.1", "198.51.100.42", "203.0.113.9", "not-an-ip"} {
		loc := resolver.Lookup(context.Background(), ip)
		if loc.Country != "" || loc.Region != "" || loc.City != "" {
			t.Fatalf("expected empty geo for non-public IP %q, got %+v", ip, loc)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("non-public IPs must not trigger outbound HTTP calls, got %d", got)
	}

	// 上游超时应静默降级为空归属而不报错。
	degraded := resolver.Lookup(context.Background(), "1.1.1.1")
	if degraded.Country != "" || degraded.City != "" {
		t.Fatalf("expected empty geo on upstream timeout, got %+v", degraded)
	}

	// 空 endpoint 禁用模式下直接返回空归属。
	disabled := NewIPLocationResolver("", time.Second)
	if got := disabled.Lookup(context.Background(), "8.8.8.8"); got.Country != "" {
		t.Fatalf("disabled resolver must return empty geo, got %+v", got)
	}
}

func TestIPLocationResolver_RedisSharedCacheHashedKey(t *testing.T) {
	mr := miniredis.RunT(t)
	store, err := cache.NewRedisStore("redis://"+mr.Addr()+"/0", "umami-geo")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"alpha2_code": "CN",
				"province":    "上海",
				"city":        "上海",
				"longitude":   "121.4737",
				"latitude":    "31.2304",
			},
		})
	}))
	defer srv.Close()

	nodeA := NewIPLocationResolver(srv.URL, time.Second).WithCacheStore(store)
	nodeB := NewIPLocationResolver(srv.URL, time.Second).WithCacheStore(store)

	locA := nodeA.Lookup(context.Background(), "114.114.114.114")
	if locA.Country != "CN" || locA.City != "上海" {
		t.Fatalf("unexpected nodeA geo result: %+v", locA)
	}
	// 节点 B 必须直接命中 Redis 共享缓存，上游总调用次数保持为 1。
	locB := nodeB.Lookup(context.Background(), "114.114.114.114")
	if locB.Country != "CN" || locB.City != "上海" || hits.Load() != 1 {
		t.Fatalf("expected nodeB redis cache hit with 1 upstream call, got loc=%+v hits=%d", locB, hits.Load())
	}

	// 核验 Redis 中所有键名均不含明文客户端 IP（隐私红线）。
	for _, k := range mr.Keys() {
		if strings.Contains(k, "114.114.114.114") {
			t.Fatalf("redis key must not contain plaintext client IP: %q", k)
		}
	}
}
