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

var titleTagPattern = regexp.MustCompile(`(?is)<title>.*?</title>`)

// InjectShareOGMeta 将 HTML 转义后的 Open Graph 与 Twitter 卡片标签注入嵌入的 SPA index.html 头部。
// 对所有来自数据库的站点名称、域名与分享标识统一执行 html.EscapeString，防止存储型 XSS 注入。
func InjectShareOGMeta(indexHTML string, meta ShareMetadata, baseURL string) string {
	escapedName := html.EscapeString(strings.TrimSpace(meta.Name))
	escapedDomain := html.EscapeString(strings.TrimSpace(meta.Domain))
	escapedSlug := html.EscapeString(strings.TrimSpace(meta.ShareID))
	titleText := escapedName + " - Umami Analytics"
	descText := "Public analytics overview for " + escapedDomain
	if escapedDomain == "" {
		descText = "Public analytics overview"
	}

	canonical := "/share/" + escapedSlug
	if trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmedBase != "" {
		canonical = html.EscapeString(trimmedBase) + "/share/" + escapedSlug
	}

	metaBlock := fmt.Sprintf(
		"\n  <meta property=\"og:type\" content=\"website\" />\n"+
			"  <meta property=\"og:title\" content=\"%s\" />\n"+
			"  <meta property=\"og:description\" content=\"%s\" />\n"+
			"  <meta property=\"og:url\" content=\"%s\" />\n"+
			"  <meta name=\"twitter:card\" content=\"summary\" />\n"+
			"  <meta name=\"twitter:title\" content=\"%s\" />\n"+
			"  <meta name=\"twitter:description\" content=\"%s\" />\n"+
			"  <meta name=\"umami-share-slug\" content=\"%s\" />\n",
		titleText,
		descText,
		canonical,
		titleText,
		descText,
		escapedSlug,
	)

	rendered := indexHTML
	if titleTagPattern.MatchString(rendered) {
		rendered = titleTagPattern.ReplaceAllString(rendered, "<title>"+titleText+"</title>")
	}
	if idx := strings.Index(strings.ToLower(rendered), "</head>"); idx >= 0 {
		return rendered[:idx] + metaBlock + rendered[idx:]
	}
	return rendered + metaBlock
}
