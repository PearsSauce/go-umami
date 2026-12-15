package http

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/labstack/echo/v5"

	webembedquery "umami-go/internal/platform/webembed/application/query"
	"umami-go/internal/platform/webembed/assets"
	webembeddomain "umami-go/internal/platform/webembed/domain"
	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/response"
)

type embeddedBlob struct {
	body        []byte
	etag        string
	contentType string
}

// Handler 负责单二进制静态 SPA 托管、采集脚本零外网依赖直出与 /share/:slug 动态 OG 注入（规范 §2.2、§11.2）。
type Handler struct {
	resolveShare *webembedquery.ResolveShareMeta
	brandReader  webembeddomain.SiteBrandReader
	distFS       fs.FS
	indexHTML    string
	scripts      map[string]embeddedBlob
}

// WithSiteBrandReader 挂载动态品牌配置读取窄口，使 SPA 与公开分享页实时呈现站点名称与 Favicon。
func (h *Handler) WithSiteBrandReader(reader webembeddomain.SiteBrandReader) *Handler {
	h.brandReader = reader
	return h
}

// NewHandler 使用编译期内嵌的 dist 与 scripts 文件系统构造静态宿主处理器。
func NewHandler(resolveShare *webembedquery.ResolveShareMeta) (*Handler, error) {
	distFS, err := assets.DistFS()
	if err != nil {
		return nil, fmt.Errorf("open embedded dist fs: %w", err)
	}
	scriptsFS, err := assets.ScriptsFS()
	if err != nil {
		return nil, fmt.Errorf("open embedded scripts fs: %w", err)
	}
	return NewHandlerWithFS(resolveShare, distFS, scriptsFS)
}

const defaultFallbackIndexHTML = `<!doctype html><html lang="zh-CN"><head><meta charset="UTF-8" /><title>Umami Analytics</title></head><body><div id="root"></div></body></html>`

// NewHandlerWithFS 允许单测注入内存文件系统验证脚本响应、资产缓存、OG 转义与 API 404 隔离。
func NewHandlerWithFS(resolveShare *webembedquery.ResolveShareMeta, distFS, scriptsFS fs.FS) (*Handler, error) {
	indexHTML := defaultFallbackIndexHTML
	indexBytes, err := fs.ReadFile(distFS, "index.html")
	if err == nil {
		indexHTML = string(indexBytes)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read embedded index.html: %w", err)
	}

	scriptNames := []string{"script.js"}
	scripts := make(map[string]embeddedBlob, len(scriptNames))
	for _, name := range scriptNames {
		raw, readErr := fs.ReadFile(scriptsFS, name)
		if readErr != nil {
			if errors.Is(readErr, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read embedded script %s: %w", name, readErr)
		}
		sum := sha256.Sum256(raw)
		scripts[name] = embeddedBlob{
			body:        raw,
			etag:        fmt.Sprintf("\"%x\"", sum[:8]),
			contentType: "application/javascript; charset=utf-8",
		}
	}

	return &Handler{
		resolveShare: resolveShare,
		distFS:       distFS,
		indexHTML:    indexHTML,
		scripts:      scripts,
	}, nil
}

// RegisterRoutes 注册公开采集脚本、/share/:slug 动态 OG 页面、不可变构建资产与 SPA 回退路由。
// 所有路径均属于 publicProtocolPaths 显式豁免集，且 SPA 回退严禁吞噬 /v1 与 /api 未命中路径。
func (h *Handler) RegisterRoutes(e *echo.Echo) {
	// public-protocol: tracker-script
	e.GET("/script.js", h.serveScript("script.js"))
	// public-protocol: share-page
	e.GET("/share/:slug", h.ServeSharePage)
	// public-protocol: share-page-subpath
	e.GET("/share/:slug/*", h.ServeSharePage)
	// public-protocol: spa-immutable-assets
	e.GET("/assets/*", h.ServeAsset)
	// public-protocol: spa-root
	e.GET("/", h.ServeSPAFallback)
	// public-protocol: spa-fallback
	e.GET("/*", h.ServeSPAFallback)
}

func (h *Handler) serveScript(name string) echo.HandlerFunc {
	return func(c *echo.Context) error {
		blob, ok := h.scripts[name]
		if !ok {
			return response.FailErr(c, apperr.New(apperr.CodeNotFound, nil))
		}
		hdr := c.Response().Header()
		hdr.Set("ETag", blob.etag)
		hdr.Set("Cache-Control", "public, max-age=3600")
		hdr.Set("X-Content-Type-Options", "nosniff")
		hdr.Set("Access-Control-Allow-Origin", "*")
		if strings.TrimSpace(c.Request().Header.Get("If-None-Match")) == blob.etag {
			return c.NoContent(http.StatusNotModified)
		}
		return c.Blob(http.StatusOK, blob.contentType, blob.body)
	}
}

func (h *Handler) ServeSharePage(c *echo.Context) error {
	slug := strings.TrimSpace(c.Param("slug"))
	meta, err := h.resolveShare.Handle(c.Request().Context(), slug)
	if err != nil {
		if errors.Is(err, webembeddomain.ErrShareNotFound) {
			return response.FailErr(c, apperr.New(apperr.CodeNotFound, err))
		}
		return response.FailErr(c, apperr.New(apperr.CodeInternal, err))
	}

	scheme := requestServedScheme(c)
	baseURL := ""
	if host := strings.TrimSpace(c.Request().Host); host != "" {
		baseURL = scheme + "://" + host
	}
	var brand webembeddomain.SiteBrandMeta
	if h.brandReader != nil {
		brand = h.brandReader.CurrentSiteBrand()
	}
	rendered := webembeddomain.InjectShareOGMetaWithBrand(h.indexHTML, meta, baseURL, brand)
	rendered = webembeddomain.InjectServedProtoMeta(rendered, scheme)

	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	return c.HTML(http.StatusOK, rendered)
}

func (h *Handler) ServeAsset(c *echo.Context) error {
	rel := cleanSubPath(c.Param("*"))
	if rel == "" {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, nil))
	}
	return h.serveDistFile(c, "assets/"+rel, "public, max-age=31536000, immutable")
}

func (h *Handler) ServeSPAFallback(c *echo.Context) error {
	reqPath := c.Request().URL.Path
	// API 与控制台后端未命中路径必须返回统一 JSON 404，禁止回退到前端 index.html。
	if reqPath == "/v1" || strings.HasPrefix(reqPath, "/v1/") ||
		reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, nil))
	}

	if rel := cleanSubPath(reqPath); rel != "" && rel != "index.html" {
		if info, err := fs.Stat(h.distFS, rel); err == nil && !info.IsDir() {
			return h.serveDistFile(c, rel, "public, max-age=3600")
		}
	}

	rendered := h.indexHTML
	if h.brandReader != nil {
		rendered = webembeddomain.InjectSiteBrandMeta(rendered, h.brandReader.CurrentSiteBrand())
	}
	rendered = webembeddomain.InjectServedProtoMeta(rendered, requestServedScheme(c))

	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	return c.HTML(http.StatusOK, rendered)
}

func (h *Handler) serveDistFile(c *echo.Context, filePath, cacheControl string) error {
	raw, err := fs.ReadFile(h.distFS, filePath)
	if err != nil {
		return response.FailErr(c, apperr.New(apperr.CodeNotFound, err))
	}
	sum := sha256.Sum256(raw)
	etag := fmt.Sprintf("\"%x\"", sum[:8])
	hdr := c.Response().Header()
	hdr.Set("ETag", etag)
	hdr.Set("Cache-Control", cacheControl)
	hdr.Set("X-Content-Type-Options", "nosniff")
	// 静态构建产物（JS/CSS/字体等）无敏感数据且由 Vite 以 ES Module CORS 模式加载；
	// 显式放行无凭据 *，避免内置 WebView（如 QQ WKWebView）在 http→https 跳转或 Origin: null 下触发模块 CORS 拦截。
	hdr.Set("Access-Control-Allow-Origin", "*")
	if strings.TrimSpace(c.Request().Header.Get("If-None-Match")) == etag {
		return c.NoContent(http.StatusNotModified)
	}
	return c.Blob(http.StatusOK, detectContentType(filePath), raw)
}

func requestServedScheme(c *echo.Context) string {
	if c.Request().TLS != nil {
		return "https"
	}
	if forwarded := strings.TrimSpace(c.Request().Header.Get("X-Forwarded-Proto")); forwarded != "" {
		first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
		if strings.EqualFold(first, "https") {
			return "https"
		}
	}
	if strings.EqualFold(c.Scheme(), "https") {
		return "https"
	}
	return "http"
}

func cleanSubPath(raw string) string {
	cleaned := strings.TrimPrefix(path.Clean("/"+raw), "/")
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return ""
	}
	return cleaned
}

func detectContentType(filePath string) string {
	switch strings.ToLower(path.Ext(filePath)) {
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		if guessed := mime.TypeByExtension(path.Ext(filePath)); guessed != "" {
			return guessed
		}
		return "application/octet-stream"
	}
}
