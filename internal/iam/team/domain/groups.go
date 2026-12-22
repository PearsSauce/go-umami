package domain

import (
	"fmt"
	"strings"
)

// Surface 标识权限所属交互面，管理面与客户面码与组均不互通（规范 §2.5、§10.1）。
type Surface string

const (
	SurfaceAdmin Surface = "admin"
	SurfaceMe    Surface = "me"
)

// GroupSpec 定义权限组目录项。
type GroupSpec struct {
	Key     string
	Domain  string
	Surface Surface
	Name    string
}

// ActionSpec 定义动作权限码目录项；页面码的 GroupKey 必须为空。
type ActionSpec struct {
	Code     string
	Domain   string
	Surface  Surface
	GroupKey string
	IsPage   bool
}

// Groups 为全仓权限组唯一真源（规范 §10.1）。
var Groups = map[string]GroupSpec{
	"admin.iam.user":          {Key: "admin.iam.user", Domain: "iam", Surface: SurfaceAdmin, Name: "用户管理"},
	"admin.iam.team":          {Key: "admin.iam.team", Domain: "iam", Surface: SurfaceAdmin, Name: "团队与权限管理"},
	"admin.workspace.website": {Key: "admin.workspace.website", Domain: "workspace", Surface: SurfaceAdmin, Name: "全站站点托管治理"},
	"admin.platform.config":   {Key: "admin.platform.config", Domain: "platform", Surface: SurfaceAdmin, Name: "平台运行配置"},
	"me.iam.user":             {Key: "me.iam.user", Domain: "iam", Surface: SurfaceMe, Name: "个人档案与口令管理"},
	"me.iam.authn":            {Key: "me.iam.authn", Domain: "iam", Surface: SurfaceMe, Name: "个人会话管理"},
	"me.iam.security":         {Key: "me.iam.security", Domain: "iam", Surface: SurfaceMe, Name: "双因素认证与二次确认"},
	"me.iam.team":             {Key: "me.iam.team", Domain: "iam", Surface: SurfaceMe, Name: "团队协作与成员权限"},
	"me.iam.apikey":           {Key: "me.iam.apikey", Domain: "iam", Surface: SurfaceMe, Name: "开放 API 密钥管理"},
	"me.workspace.website":    {Key: "me.workspace.website", Domain: "workspace", Surface: SurfaceMe, Name: "站点管理"},
	"me.workspace.segment":    {Key: "me.workspace.segment", Domain: "workspace", Surface: SurfaceMe, Name: "分段与时间线标注"},
	"me.workspace.link":       {Key: "me.workspace.link", Domain: "workspace", Surface: SurfaceMe, Name: "短链与像素追踪"},
	"me.workspace.board":      {Key: "me.workspace.board", Domain: "workspace", Surface: SurfaceMe, Name: "自定义看板"},
	"me.analytics.overview":   {Key: "me.analytics.overview", Domain: "analytics", Surface: SurfaceMe, Name: "概览分析"},
	"me.analytics.report":     {Key: "me.analytics.report", Domain: "analytics", Surface: SurfaceMe, Name: "高级分析报表"},
	"me.analytics.experience": {Key: "me.analytics.experience", Domain: "analytics", Surface: SurfaceMe, Name: "体验分析（错误监控与性能指标）"},
}

// Actions 为全仓动作与页面权限码唯一真源，由 cmd/routecheck 与启动期 ValidateCatalogs 共同校验。
var Actions = map[string]ActionSpec{
	"iam.user.read":                 {Code: "iam.user.read", Domain: "iam", Surface: SurfaceAdmin, GroupKey: "admin.iam.user"},
	"iam.user.write":                {Code: "iam.user.write", Domain: "iam", Surface: SurfaceAdmin, GroupKey: "admin.iam.user"},
	"iam.team.read":                 {Code: "iam.team.read", Domain: "iam", Surface: SurfaceAdmin, GroupKey: "admin.iam.team"},
	"iam.team.write":                {Code: "iam.team.write", Domain: "iam", Surface: SurfaceAdmin, GroupKey: "admin.iam.team"},
	"workspace.website.read":        {Code: "workspace.website.read", Domain: "workspace", Surface: SurfaceAdmin, GroupKey: "admin.workspace.website"},
	"workspace.website.write":       {Code: "workspace.website.write", Domain: "workspace", Surface: SurfaceAdmin, GroupKey: "admin.workspace.website"},
	"platform.health.read":          {Code: "platform.health.read", Domain: "platform", Surface: SurfaceAdmin, GroupKey: "admin.platform.config"},
	"platform.settings.read":        {Code: "platform.settings.read", Domain: "platform", Surface: SurfaceAdmin, GroupKey: "admin.platform.config"},
	"platform.settings.write":       {Code: "platform.settings.write", Domain: "platform", Surface: SurfaceAdmin, GroupKey: "admin.platform.config"},
	"me.iam.user.read":              {Code: "me.iam.user.read", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.user"},
	"me.iam.user.write":             {Code: "me.iam.user.write", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.user"},
	"me.iam.authn.write":            {Code: "me.iam.authn.write", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.authn"},
	"me.iam.authn.logout":           {Code: "me.iam.authn.logout", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.authn"},
	"me.iam.security.read":          {Code: "me.iam.security.read", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.security"},
	"me.iam.security.write":         {Code: "me.iam.security.write", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.security"},
	"me.iam.team.read":              {Code: "me.iam.team.read", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.team"},
	"me.iam.team.write":             {Code: "me.iam.team.write", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.team"},
	"me.iam.apikey.read":            {Code: "me.iam.apikey.read", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.apikey"},
	"me.iam.apikey.write":           {Code: "me.iam.apikey.write", Domain: "iam", Surface: SurfaceMe, GroupKey: "me.iam.apikey"},
	"me.workspace.website.read":     {Code: "me.workspace.website.read", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.website"},
	"me.workspace.website.write":    {Code: "me.workspace.website.write", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.website"},
	"me.workspace.segment.read":     {Code: "me.workspace.segment.read", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.segment"},
	"me.workspace.segment.write":    {Code: "me.workspace.segment.write", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.segment"},
	"me.workspace.link.read":        {Code: "me.workspace.link.read", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.link"},
	"me.workspace.link.write":       {Code: "me.workspace.link.write", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.link"},
	"me.workspace.board.read":       {Code: "me.workspace.board.read", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.board"},
	"me.workspace.board.write":      {Code: "me.workspace.board.write", Domain: "workspace", Surface: SurfaceMe, GroupKey: "me.workspace.board"},
	"me.analytics.overview.read":    {Code: "me.analytics.overview.read", Domain: "analytics", Surface: SurfaceMe, GroupKey: "me.analytics.overview"},
	"me.analytics.report.read":      {Code: "me.analytics.report.read", Domain: "analytics", Surface: SurfaceMe, GroupKey: "me.analytics.report"},
	"me.analytics.experience.read":  {Code: "me.analytics.experience.read", Domain: "analytics", Surface: SurfaceMe, GroupKey: "me.analytics.experience"},
	"me.analytics.experience.write": {Code: "me.analytics.experience.write", Domain: "analytics", Surface: SurfaceMe, GroupKey: "me.analytics.experience"},
}

// ValidateCatalogs 在服务启动期守六条不变量（规范 §10.1）：
// 1. 每枚动作码字段完整且 map 键与 Code 一致；
// 2. 动作码所挂 GroupKey 必须在 Groups 中已登记；
// 3. Groups 的 map 键与 Key 一致；
// 4. 动作码与所属组同域同面（不跨域、不跨面）；
// 5. 页面码不挂动作组；
// 6. 每个已登记组至少包含一枚动作码。
func ValidateCatalogs() error {
	groupCount := make(map[string]int, len(Groups))
	for k, g := range Groups {
		if k == "" || g.Key != k || g.Domain == "" {
			return fmt.Errorf("invalid permission group %q", k)
		}
		groupCount[k] = 0
	}

	for k, a := range Actions {
		if k == "" || a.Code != k || a.Domain == "" {
			return fmt.Errorf("invalid permission action %q", k)
		}
		if a.Surface == SurfaceMe && !strings.HasPrefix(a.Code, "me.") {
			return fmt.Errorf("me-surface permission %q missing me prefix", a.Code)
		}
		if a.Surface == SurfaceAdmin && strings.HasPrefix(a.Code, "me.") {
			return fmt.Errorf("admin-surface permission %q must not carry me prefix", a.Code)
		}
		if a.IsPage {
			if a.GroupKey != "" {
				return fmt.Errorf("page permission %q must not attach to action group %q", a.Code, a.GroupKey)
			}
			continue
		}
		g, ok := Groups[a.GroupKey]
		if !ok {
			return fmt.Errorf("action %q references unregistered group %q", a.Code, a.GroupKey)
		}
		if g.Domain != a.Domain || g.Surface != a.Surface {
			return fmt.Errorf("action %q (%s/%s) mismatches group %q (%s/%s)", a.Code, a.Domain, a.Surface, g.Key, g.Domain, g.Surface)
		}
		groupCount[g.Key]++
	}

	for k, cnt := range groupCount {
		if cnt == 0 {
			return fmt.Errorf("permission group %q has zero registered actions", k)
		}
	}
	return nil
}
