package geoip

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	eventdomain "umami-go/internal/ingest/event/domain"
	"umami-go/shared/infrastructure/cache"
)

const (
	defaultPositiveTTL = 24 * time.Hour
	defaultNegativeTTL = 2 * time.Minute
	maxCacheEntries    = 20000
	maxConcurrentCalls = 16
	maxResponseBytes   = 16 * 1024
)

// nonPublicPrefixes 屏蔽内网、CGNAT、文档保留段与基准测试段，避免本地开发与测试流量触发无意义外呼。
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF Protocol Assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // RFC 5737 TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // RFC 2544 Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // RFC 5737 TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // RFC 5737 TEST-NET-3
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("2001:db8::/32"), // RFC 3849 IPv6 Documentation
}

type cacheEntry struct {
	loc       eventdomain.GeoLocation
	expiresAt time.Time
}

type inflightCall struct {
	done chan struct{}
	loc  eventdomain.GeoLocation
}

type ipLocationEnvelope struct {
	Code int `json:"code"`
	Data struct {
		Alpha2Code string `json:"alpha2_code"`
		Province   string `json:"province"`
		City       string `json:"city"`
		Longitude  string `json:"longitude"`
		Latitude   string `json:"latitude"`
	} `json:"data"`
}

// IPLocationResolver 调用兼容 https://v1.tqq.me/v1/ipLocation 契约的归属地服务，
// 内置内存 TTL 缓存、同 IP 并发去重（singleflight）、并发信号量上限与短超时降级。
// 客户端 IP 仅在内存中作为查询与缓存键使用，不写入磁盘、日志或数据库。
type IPLocationResolver struct {
	endpoint    string
	client      *http.Client
	positiveTTL time.Duration
	negativeTTL time.Duration
	sem         chan struct{}
	store       cache.Store

	mu       sync.RWMutex
	cache    map[string]cacheEntry
	inflight map[string]*inflightCall
}

// NewIPLocationResolver 构造带缓存与降级保护的归属地解析器；endpoint 为空时退化为空实现。
func NewIPLocationResolver(endpoint string, timeout time.Duration) *IPLocationResolver {
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	return &IPLocationResolver{
		endpoint: strings.TrimSpace(endpoint),
		client: &http.Client{
			Timeout: timeout,
		},
		positiveTTL: defaultPositiveTTL,
		negativeTTL: defaultNegativeTTL,
		sem:         make(chan struct{}, maxConcurrentCalls),
		cache:       make(map[string]cacheEntry),
		inflight:    make(map[string]*inflightCall),
	}
}

// WithCacheStore 挂载共享 Redis 缓存（键经 SHA-256 脱敏散列，严禁在 Redis 中出现明文客户端 IP）。
func (r *IPLocationResolver) WithCacheStore(store cache.Store) *IPLocationResolver {
	r.store = store
	return r
}

// Lookup 解析公网客户端 IP 的国家、省/州、城市与城市级经纬度。
// 内网 IP、超时、上游故障或并发槽位已满时均立即返回空结果，不阻断采集入口。
func (r *IPLocationResolver) Lookup(ctx context.Context, rawIP string) eventdomain.GeoLocation {
	if r == nil || r.endpoint == "" {
		return eventdomain.GeoLocation{}
	}
	ip, ok := normalizePublicIP(rawIP)
	if !ok {
		return eventdomain.GeoLocation{}
	}

	now := time.Now().UTC()
	r.mu.RLock()
	if entry, hit := r.cache[ip]; hit && now.Before(entry.expiresAt) {
		r.mu.RUnlock()
		return entry.loc
	}
	r.mu.RUnlock()

	// L2 共享 Redis 缓存（脱敏哈希键），多实例共享归属地结果并降低外部接口请求频次。
	redisKey := hashGeoIPKey(ip)
	if r.store != nil && r.store.Enabled() {
		rCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		cached, hit, err := cache.GetJSON[eventdomain.GeoLocation](rCtx, r.store, redisKey)
		cancel()
		if err == nil && hit {
			localTTL := 5 * time.Minute
			if cached.Country == "" {
				localTTL = r.negativeTTL
			}
			r.mu.Lock()
			if len(r.cache) >= maxCacheEntries {
				r.evictCacheLocked(now)
			}
			r.cache[ip] = cacheEntry{loc: cached, expiresAt: now.Add(localTTL)}
			r.mu.Unlock()
			return cached
		}
	}

	r.mu.Lock()
	if entry, hit := r.cache[ip]; hit && now.Before(entry.expiresAt) {
		r.mu.Unlock()
		return entry.loc
	}
	if call, running := r.inflight[ip]; running {
		r.mu.Unlock()
		select {
		case <-call.done:
			return call.loc
		case <-ctx.Done():
			return eventdomain.GeoLocation{}
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	r.inflight[ip] = call
	r.mu.Unlock()

	loc, positive := r.fetchRemote(ctx, ip)

	ttl := r.negativeTTL
	if positive {
		ttl = r.positiveTTL
	}
	call.loc = loc

	if r.store != nil && r.store.Enabled() {
		wCtx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		_ = cache.SetJSON(wCtx, r.store, redisKey, loc, ttl)
		cancel()
	}

	r.mu.Lock()
	if len(r.cache) >= maxCacheEntries {
		r.evictCacheLocked(time.Now().UTC())
	}
	r.cache[ip] = cacheEntry{
		loc:       loc,
		expiresAt: time.Now().UTC().Add(ttl),
	}
	delete(r.inflight, ip)
	close(call.done)
	r.mu.Unlock()

	return loc
}

func (r *IPLocationResolver) fetchRemote(ctx context.Context, ip string) (eventdomain.GeoLocation, bool) {
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		// 外呼并发槽位满载时直接降级，防止上游抖动拖垮采集热路径。
		return eventdomain.GeoLocation{}, false
	}

	u, err := url.Parse(r.endpoint)
	if err != nil {
		return eventdomain.GeoLocation{}, false
	}
	q := u.Query()
	q.Set("ip", ip)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return eventdomain.GeoLocation{}, false
	}
	req.Header.Set("Accept", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		return eventdomain.GeoLocation{}, false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return eventdomain.GeoLocation{}, false
	}

	var env ipLocationEnvelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&env); err != nil {
		return eventdomain.GeoLocation{}, false
	}
	if env.Code != 200 {
		return eventdomain.GeoLocation{}, false
	}

	country := strings.ToUpper(strings.TrimSpace(env.Data.Alpha2Code))
	if len(country) != 2 {
		return eventdomain.GeoLocation{}, false
	}

	region := sanitizeGeoText(env.Data.Province)
	city := sanitizeGeoText(env.Data.City)
	lat, lng := parseLatLng(env.Data.Latitude, env.Data.Longitude)

	return eventdomain.GeoLocation{
		Country:   country,
		Region:    region,
		City:      city,
		Latitude:  lat,
		Longitude: lng,
	}, true
}

func (r *IPLocationResolver) evictCacheLocked(now time.Time) {
	for k, v := range r.cache {
		if !now.Before(v.expiresAt) {
			delete(r.cache, k)
		}
	}
	if len(r.cache) < maxCacheEntries {
		return
	}
	// 仍满载时按配额清理半数条目以保持 O(1) 均摊与有界内存占用。
	target := len(r.cache) / 2
	for k := range r.cache {
		delete(r.cache, k)
		target--
		if target <= 0 {
			break
		}
	}
}

func hashGeoIPKey(normalizedIP string) string {
	sum := sha256.Sum256([]byte(normalizedIP))
	return "geo:ip:" + hex.EncodeToString(sum[:16])
}

func normalizePublicIP(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return "", false
	}
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return "", false
	}
	for _, pfx := range nonPublicPrefixes {
		if pfx.Contains(addr) {
			return "", false
		}
	}
	return addr.String(), true
}

func sanitizeGeoText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "内网", "局域网", "保留地址", "保留ip", "未知", "unknown", "none", "null", "-":
		return ""
	}
	if len(s) > 100 {
		return s[:100]
	}
	return s
}

func parseLatLng(rawLat, rawLng string) (*float64, *float64) {
	latStr := strings.TrimSpace(rawLat)
	lngStr := strings.TrimSpace(rawLng)
	if latStr == "" || lngStr == "" {
		return nil, nil
	}
	lat, err1 := strconv.ParseFloat(latStr, 64)
	lng, err2 := strconv.ParseFloat(lngStr, 64)
	if err1 != nil || err2 != nil {
		return nil, nil
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 || (lat == 0 && lng == 0) {
		return nil, nil
	}
	return &lat, &lng
}
