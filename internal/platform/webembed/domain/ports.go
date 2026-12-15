package domain

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// ErrShareNotFound 表示分享标识无效、已关闭分享或关联站点已软删。
var ErrShareNotFound = errors.New("webembed: share link not found")

// ShareMetadata 为公开分享页面服务端渲染 Open Graph 标签所需的最小脱敏元数据。
type ShareMetadata struct {
	WebsiteID uuid.UUID
	Name      string
	Domain    string
	ShareID   string
}

// ShareSiteReader 是 platform.webembed 向 workspace.website 声明的消费方窄口（通则 §1.8）。
type ShareSiteReader interface {
	FindShareMetadata(ctx context.Context, shareID string) (ShareMetadata, error)
}

// SiteBrandMeta 表示服务端直出 HTML <head> 所需的脱敏站点品牌信息。
type SiteBrandMeta struct {
	SiteName       string
	SiteSubtitle   string
	SiteFaviconURL string
	SiteURL        string
}

// SiteBrandReader 是 platform.webembed 向 platform.settings 声明的品牌配置读取窄口（通则 §1.8）。
type SiteBrandReader interface {
	CurrentSiteBrand() SiteBrandMeta
}

var (
	titleTagPattern   = regexp.MustCompile(`(?is)<title>.*?</title>`)
	faviconTagPattern = regexp.MustCompile(`(?is)<link[^>]*rel=["'](?:shortcut\s+)?icon["'][^>]*>`)
)

// InjectSiteBrandMeta 将实时站点名称、简介与自定义 Favicon 注入 SPA index.html（全量 HTML 转义防 XSS）。
func InjectSiteBrandMeta(indexHTML string, brand SiteBrandMeta) string {
	siteName := strings.TrimSpace(brand.SiteName)
	if siteName == "" {
		siteName = "Umami"
	}
	escapedName := html.EscapeString(siteName)
	rendered := indexHTML
	if titleTagPattern.MatchString(rendered) {
		rendered = titleTagPattern.ReplaceAllString(rendered, "<title>"+escapedName+"</title>")
	}
	if fav := strings.TrimSpace(brand.SiteFaviconURL); fav != "" {
		favTag := fmt.Sprintf(`<link rel="icon" href="%s" />`, html.EscapeString(fav))
		if faviconTagPattern.MatchString(rendered) {
			rendered = faviconTagPattern.ReplaceAllString(rendered, favTag)
		} else if idx := strings.Index(strings.ToLower(rendered), "</head>"); idx >= 0 {
			rendered = rendered[:idx] + "\n  " + favTag + "\n" + rendered[idx:]
		}
	}
	if sub := strings.TrimSpace(brand.SiteSubtitle); sub != "" {
		descTag := fmt.Sprintf("\n  <meta name=\"description\" content=\"%s\" />\n", html.EscapeString(sub))
		if idx := strings.Index(strings.ToLower(rendered), "</head>"); idx >= 0 {
			rendered = rendered[:idx] + descTag + rendered[idx:]
		}
	}
	return rendered
}

// InjectServedProtoMeta 在请求经由 HTTPS（含反代 X-Forwarded-Proto: https）下发 HTML 时写入协议标记，
// 使内置 WebView（如 iOS QQ WKWebView 打开裸域名残留 http:// 文档基址）在挂载 React 前立即统一切换至 https://，
// 避免同页内 http:// 与 https:// 两套 ES Module 重复执行并争抢 #root。
func InjectServedProtoMeta(indexHTML string, scheme string) string {
	if !strings.EqualFold(strings.TrimSpace(scheme), "https") {
		return indexHTML
	}
	const protoTag = "\n  <meta name=\"umami-served-proto\" content=\"https\" />\n"
	if idx := strings.Index(strings.ToLower(indexHTML), "</head>"); idx >= 0 {
		return indexHTML[:idx] + protoTag + indexHTML[idx:]
	}
	return indexHTML + protoTag
}

// InjectShareOGMeta 将 HTML 转义后的 Open Graph 与 Twitter 卡片标签注入嵌入的 SPA index.html 头部。
// 对所有来自数据库的站点名称、域名与分享标识统一执行 html.EscapeString，防止存储型 XSS 注入。
func InjectShareOGMeta(indexHTML string, meta ShareMetadata, baseURL string) string {
	return InjectShareOGMetaWithBrand(indexHTML, meta, baseURL, SiteBrandMeta{SiteName: "Umami Analytics"})
}

// InjectShareOGMetaWithBrand 结合平台动态品牌配置渲染公开分享页标题与 OG 元数据。
func InjectShareOGMetaWithBrand(indexHTML string, meta ShareMetadata, baseURL string, brand SiteBrandMeta) string {
	escapedName := html.EscapeString(strings.TrimSpace(meta.Name))
	escapedDomain := html.EscapeString(strings.TrimSpace(meta.Domain))
	escapedSlug := html.EscapeString(strings.TrimSpace(meta.ShareID))
	brandName := strings.TrimSpace(brand.SiteName)
	if brandName == "" {
		brandName = "Umami Analytics"
	}
	escapedBrand := html.EscapeString(brandName)
	titleText := escapedName + " - " + escapedBrand
	descText := "Public analytics overview for " + escapedDomain
	if escapedDomain == "" {
		if sub := strings.TrimSpace(brand.SiteSubtitle); sub != "" {
			descText = html.EscapeString(sub)
		} else {
			descText = "Public analytics overview"
		}
	}

	effectiveBase := strings.TrimRight(strings.TrimSpace(brand.SiteURL), "/")
	if effectiveBase == "" {
		effectiveBase = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
	canonical := "/share/" + escapedSlug
	if effectiveBase != "" {
		canonical = html.EscapeString(effectiveBase) + "/share/" + escapedSlug
	}

	metaBlock := fmt.Sprintf(
		"\n  <meta property=\"og:type\" content=\"website\" />\n"+
			"  <meta property=\"og:site_name\" content=\"%s\" />\n"+
			"  <meta property=\"og:title\" content=\"%s\" />\n"+
			"  <meta property=\"og:description\" content=\"%s\" />\n"+
			"  <meta property=\"og:url\" content=\"%s\" />\n"+
			"  <meta name=\"twitter:card\" content=\"summary\" />\n"+
			"  <meta name=\"twitter:title\" content=\"%s\" />\n"+
			"  <meta name=\"twitter:description\" content=\"%s\" />\n"+
			"  <meta name=\"umami-share-slug\" content=\"%s\" />\n",
		escapedBrand,
		titleText,
		descText,
		canonical,
		titleText,
		descText,
		escapedSlug,
	)

	rendered := indexHTML
	if fav := strings.TrimSpace(brand.SiteFaviconURL); fav != "" {
		favTag := fmt.Sprintf(`<link rel="icon" href="%s" />`, html.EscapeString(fav))
		if faviconTagPattern.MatchString(rendered) {
			rendered = faviconTagPattern.ReplaceAllString(rendered, favTag)
		}
	}
	if titleTagPattern.MatchString(rendered) {
		rendered = titleTagPattern.ReplaceAllString(rendered, "<title>"+titleText+"</title>")
	}
	if idx := strings.Index(strings.ToLower(rendered), "</head>"); idx >= 0 {
		return rendered[:idx] + metaBlock + rendered[idx:]
	}
	return rendered + metaBlock
}
