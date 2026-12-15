package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v5"

	webembedquery "umami-go/internal/platform/webembed/application/query"
	webembeddomain "umami-go/internal/platform/webembed/domain"
	webembedhttp "umami-go/internal/platform/webembed/interfaces/http"
	"umami-go/shared/infrastructure/database"
)

type fakeTx struct{}

func (fakeTx) Commit(context.Context) error   { return nil }
func (fakeTx) Rollback(context.Context) error { return nil }
func (fakeTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}
func (fakeTx) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (fakeTx) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }
func (fakeTx) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, nil
}

type fakeTxMgr struct{}

func (fakeTxMgr) Begin(context.Context) (database.Transaction, error)         { return fakeTx{}, nil }
func (fakeTxMgr) BeginReadOnly(context.Context) (database.Transaction, error) { return fakeTx{}, nil }

type stubShareReader struct {
	items map[string]webembeddomain.ShareMetadata
}

func (s *stubShareReader) FindShareMetadata(ctx context.Context, shareID string) (webembeddomain.ShareMetadata, error) {
	if _, err := database.MustTx(ctx); err != nil {
		return webembeddomain.ShareMetadata{}, err
	}
	meta, ok := s.items[shareID]
	if !ok {
		return webembeddomain.ShareMetadata{}, webembeddomain.ErrShareNotFound
	}
	return meta, nil
}

func newTestServer(t *testing.T, shares map[string]webembeddomain.ShareMetadata) *echo.Echo {
	t.Helper()
	distFS := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte("<!doctype html><html><head><title>Umami</title></head><body><div id=\"root\"></div></body></html>")},
		"assets/app-123.js": &fstest.MapFile{Data: []byte("console.log('ok');")},
	}
	scriptsFS := fstest.MapFS{
		"script.js": &fstest.MapFile{Data: []byte("/*tracker*/(()=>{})()")},
	}
	uc := webembedquery.NewResolveShareMeta(fakeTxMgr{}, &stubShareReader{items: shares})
	h, err := webembedhttp.NewHandlerWithFS(uc, distFS, scriptsFS)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}
	e := echo.New()
	h.RegisterRoutes(e)
	return e
}

func TestSharePageInjectsEscapedOGMeta(t *testing.T) {
	e := newTestServer(t, map[string]webembeddomain.ShareMetadata{
		"demo-slug": {
			WebsiteID: uuid.New(),
			Name:      `Acme "<script>alert(1)</script>" Site`,
			Domain:    "acme.example",
			ShareID:   "demo-slug",
		},
	})

	req := httptest.NewRequest(http.MethodGet, "http://analytics.local/share/demo-slug", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("raw script tag leaked into OG HTML: %s", body)
	}
	if !strings.Contains(body, `property="og:title"`) || !strings.Contains(body, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Fatalf("expected escaped og:title meta tag, got: %s", body)
	}
	if !strings.Contains(body, `name="umami-share-slug" content="demo-slug"`) {
		t.Fatalf("expected umami-share-slug meta tag, got: %s", body)
	}
}

func TestSharePageReturns404WhenDisabledOrMissing(t *testing.T) {
	e := newTestServer(t, map[string]webembeddomain.ShareMetadata{})
	req := httptest.NewRequest(http.MethodGet, "/share/nonexistent", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown share slug, got %d", rec.Code)
	}
}

func TestEmbeddedScriptsAndImmutableAssetsAndAPI404Guard(t *testing.T) {
	e := newTestServer(t, map[string]webembeddomain.ShareMetadata{})

	// 1. /script.js 支持 ETag 与 304
	req := httptest.NewRequest(http.MethodGet, "/script.js", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /script.js, got %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected headers: etag=%q ct=%q", etag, rec.Header().Get("Content-Type"))
	}

	req304 := httptest.NewRequest(http.MethodGet, "/script.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	e.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for matching ETag, got %d", rec304.Code)
	}

	// 2. /assets/* 带 immutable 强缓存与无凭据 ACAO=*
	reqAsset := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
	reqAsset.Header.Set("Origin", "http://analytics.local")
	recAsset := httptest.NewRecorder()
	e.ServeHTTP(recAsset, reqAsset)
	if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected asset response: code=%d cc=%q", recAsset.Code, recAsset.Header().Get("Cache-Control"))
	}
	if recAsset.Header().Get("Access-Control-Allow-Origin") != "*" || recAsset.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("expected anonymous ACAO=* on /assets/*, got acao=%q acac=%q",
			recAsset.Header().Get("Access-Control-Allow-Origin"), recAsset.Header().Get("Access-Control-Allow-Credentials"))
	}

	// 3. 未命中 /v1/* 与 /api/* 绝不回退 HTML，必须返回 JSON 404
	for _, path := range []string{"/v1/unknown/path", "/api/nonexistent"} {
		reqAPI := httptest.NewRequest(http.MethodGet, path, nil)
		recAPI := httptest.NewRecorder()
		e.ServeHTTP(recAPI, reqAPI)
		if recAPI.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d", path, recAPI.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(recAPI.Body.Bytes(), &payload); err != nil {
			t.Fatalf("expected JSON 404 for %s, got %q (%v)", path, recAPI.Body.String(), err)
		}
		if payload["code"] != "NOT_FOUND" {
			t.Fatalf("expected NOT_FOUND code for %s, got %v", path, payload["code"])
		}
	}
}

type stubBrandReader struct {
	brand webembeddomain.SiteBrandMeta
}

func (s stubBrandReader) CurrentSiteBrand() webembeddomain.SiteBrandMeta {
	return s.brand
}

func TestSPAAndShareInjectDynamicSiteBrandWithEscaping(t *testing.T) {
	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html><head><title>Umami</title><link rel="icon" href="/old.ico" /></head><body><div id="root"></div></body></html>`),
		},
	}
	scriptsFS := fstest.MapFS{}
	uc := webembedquery.NewResolveShareMeta(fakeTxMgr{}, &stubShareReader{
		items: map[string]webembeddomain.ShareMetadata{
			"site-1": {WebsiteID: uuid.New(), Name: "主站", Domain: "example.com", ShareID: "site-1"},
		},
	})
	h, err := webembedhttp.NewHandlerWithFS(uc, distFS, scriptsFS)
	if err != nil {
		t.Fatal(err)
	}
	h.WithSiteBrandReader(stubBrandReader{
		brand: webembeddomain.SiteBrandMeta{
			SiteName:       `青桔统计 <Test>`,
			SiteSubtitle:   `安全统计 "2026"`,
			SiteFaviconURL: `https://tj.tqq.me/favicon.png`,
			SiteURL:        `https://tj.tqq.me`,
		},
	})
	e := echo.New()
	h.RegisterRoutes(e)

	// 1. 根路径注入转义后的站点标题、描述与自定义 Favicon。
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<title>青桔统计 &lt;Test&gt;</title>`) {
		t.Fatalf("expected escaped site title, got: %s", body)
	}
	if !strings.Contains(body, `href="https://tj.tqq.me/favicon.png"`) || strings.Contains(body, `/old.ico`) {
		t.Fatalf("expected replaced favicon link, got: %s", body)
	}
	if !strings.Contains(body, `name="description" content="安全统计 &#34;2026&#34;"`) {
		t.Fatalf("expected escaped description meta, got: %s", body)
	}

	// 2. 分享页使用规范 SiteURL 与动态品牌名生成 OG 标签。
	recShare := httptest.NewRecorder()
	e.ServeHTTP(recShare, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/share/site-1", nil))
	shareBody := recShare.Body.String()
	if !strings.Contains(shareBody, `property="og:url" content="https://tj.tqq.me/share/site-1"`) {
		t.Fatalf("expected canonical SiteURL in og:url, got: %s", shareBody)
	}
	if !strings.Contains(shareBody, `property="og:site_name" content="青桔统计 &lt;Test&gt;"`) {
		t.Fatalf("expected escaped og:site_name, got: %s", shareBody)
	}

	// 3. 仅当请求经由 HTTPS（含 X-Forwarded-Proto: https）下发时注入 umami-served-proto，普通 HTTP 不注入。
	if strings.Contains(body, `name="umami-served-proto"`) {
		t.Fatalf("plain HTTP SPA response must not inject umami-served-proto, got: %s", body)
	}
	httpsReq := httptest.NewRequest(http.MethodGet, "http://tj.tqq.me/", nil)
	httpsReq.Header.Set("X-Forwarded-Proto", "https")
	httpsRec := httptest.NewRecorder()
	e.ServeHTTP(httpsRec, httpsReq)
	if !strings.Contains(httpsRec.Body.String(), `<meta name="umami-served-proto" content="https" />`) {
		t.Fatalf("HTTPS forwarded SPA response must inject umami-served-proto, got: %s", httpsRec.Body.String())
	}
}
