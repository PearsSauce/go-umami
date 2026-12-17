package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	sechttp "umami-go/internal/iam/security/interfaces/http"
	teamdomain "umami-go/internal/iam/team/domain"
)

// nonAPIShellPaths 标识不纳入 OpenAPI 业务契约双向校验的纯静态与前端 SPA 壳层路由。
var nonAPIShellPaths = map[string]bool{
	"/":               true,
	"/assets/*":       true,
	"/*":              true,
	"/script.js":      true,
	"/share/:slug":    true,
	"/share/:slug/*":  true,
}

var reEchoPathParam = regexp.MustCompile(`:([a-zA-Z0-9_]+)`)

// publicProtocolPaths 为显式豁免控制台 /v1/<域>/<座> 前缀与权限码的公开采集与探针路径（规范 §7.1）。
var publicProtocolPaths = map[string]bool{
	"/v1/health/drain":                              true,
	"/v1/iam/authn/me/providers":                    true,
	"/v1/platform/settings/public":                  true,
	"/api/send":                                     true,
	"/api/batch":                true,
	"/api/error":                                    true,
	"/api/vitals":                                   true,
	"/api/share/:slug/overview":                     true,
	"/api/share/:slug/totals":                       true,
	"/api/me":                                       true,
	"/api/websites":                                 true,
	"/api/websites/:website_id/active":              true,
	"/api/websites/:website_id/stats":               true,
	"/api/websites/:website_id/pageviews":           true,
	"/api/websites/:website_id/metrics":             true,
	"/api/websites/:website_id/event-data/events":   true,
	"/mcp":                                          true,
	"/script.js":                                    true,
	"/q/:slug":                  true,
	"/p/:slug":                  true,
	"/share/:slug":              true,
	"/share/:slug/*":            true,
	"/":                         true,
	"/assets/*":                 true,
	"/*":                        true,
}

type routeRecord struct {
	file        string
	line        int
	method      string
	path        string
	perm        string
	public      bool
	authSurface bool
}

func main() {
	if err := selfTest(); err != nil {
		fmt.Fprintf(os.Stderr, "routecheck self-test failed: %v\n", err)
		os.Exit(1)
	}
	if err := run("."); err != nil {
		fmt.Fprintf(os.Stderr, "routecheck failed:\n%v\n", err)
		os.Exit(1)
	}
	fmt.Println("routecheck: OK (route prefixes, surface isolation, permission catalog, auth throttle coverage, and OpenAPI bidirectional parity verified)")
}

func selfTest() error {
	badPerm := []routeRecord{
		{file: "synthetic.go", line: 10, method: "POST", path: "/v1/workspace/website/me", perm: "iam.user.read"},
	}
	if err := validateRoutes(badPerm); err == nil {
		return fmt.Errorf("expected cross-surface permission mismatch to fail")
	}
	badAdminPerm := []routeRecord{
		{file: "synthetic.go", line: 12, method: "GET", path: "/v1/iam/team/admin/:team_id/members", perm: "me.iam.team.read"},
	}
	if err := validateRoutes(badAdminPerm); err == nil {
		return fmt.Errorf("expected admin route with me permission to fail")
	}
	badAuthSurface := []routeRecord{
		{file: "synthetic.go", line: 20, method: "POST", path: "/v1/iam/authn/me/unlisted-login", authSurface: true},
	}
	if err := validateRoutes(badAuthSurface); err == nil {
		return fmt.Errorf("expected unlisted auth-surface credential route to fail")
	}
	if !sechttp.IsAuthSurfacePath("/v1/iam/authn/me/login") {
		return fmt.Errorf("authSurfacePrefixes missing /v1/iam/authn/me/login")
	}
	if err := compareOpenAPIRoutes(
		[]routeRecord{{method: "GET", path: "/v1/workspace/website/admin"}},
		map[string]bool{"POST /v1/workspace/website/admin": true},
	); err == nil {
		return fmt.Errorf("expected OpenAPI bidirectional drift to fail")
	}
	return nil
}

func run(root string) error {
	if err := teamdomain.ValidateCatalogs(); err != nil {
		return fmt.Errorf("permission catalog invalid: %w", err)
	}
	if len(sechttp.AuthSurfacePrefixes()) == 0 {
		return fmt.Errorf("scanner blind: authSurfacePrefixes is empty")
	}

	var routes []routeRecord
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return walkErr
		}
		if !strings.Contains(filepath.ToSlash(path), "/interfaces/http/") {
			return nil
		}
		found, err := extractRoutes(path)
		if err != nil {
			return err
		}
		routes = append(routes, found...)
		return nil
	})
	if err != nil {
		return err
	}
	if len(routes) == 0 {
		return fmt.Errorf("scanner blind: zero HTTP routes discovered")
	}
	if err := validateRoutes(routes); err != nil {
		return err
	}
	specRoutes, err := parseOpenAPIRoutes(filepath.Join(root, "api", "openapi", "openapi.yaml"))
	if err != nil {
		return err
	}
	if len(specRoutes) == 0 {
		return fmt.Errorf("scanner blind: zero paths discovered in api/openapi/openapi.yaml")
	}
	return compareOpenAPIRoutes(routes, specRoutes)
}

func parseOpenAPIRoutes(specPath string) (map[string]bool, error) {
	f, err := os.Open(specPath)
	if err != nil {
		return nil, fmt.Errorf("open openapi spec %s: %w", specPath, err)
	}
	defer func() { _ = f.Close() }()

	out := map[string]bool{}
	inPaths := false
	currentPath := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			inPaths = trimmed == "paths:"
			currentPath = ""
			continue
		}
		if !inPaths {
			continue
		}
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(trimmed, ":") && !strings.HasPrefix(line, "    ") {
			currentPath = strings.TrimSuffix(trimmed, ":")
			continue
		}
		if currentPath != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "      ") && strings.HasSuffix(trimmed, ":") {
			method := strings.ToUpper(strings.TrimSuffix(trimmed, ":"))
			switch method {
			case "GET", "POST", "PUT", "PATCH", "DELETE":
				out[method+" "+currentPath] = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan openapi spec: %w", err)
	}
	return out, nil
}

func compareOpenAPIRoutes(codeRoutes []routeRecord, specRoutes map[string]bool) error {
	codeSet := map[string]bool{}
	for _, r := range codeRoutes {
		if nonAPIShellPaths[r.path] {
			continue
		}
		normPath := reEchoPathParam.ReplaceAllString(r.path, `{$1}`)
		codeSet[r.method+" "+normPath] = true
	}

	var missingInSpec []string
	for key := range codeSet {
		if !specRoutes[key] {
			missingInSpec = append(missingInSpec, key)
		}
	}
	var staleInSpec []string
	for key := range specRoutes {
		if !codeSet[key] {
			staleInSpec = append(staleInSpec, key)
		}
	}
	sort.Strings(missingInSpec)
	sort.Strings(staleInSpec)

	var errs []string
	for _, k := range missingInSpec {
		errs = append(errs, fmt.Sprintf("openapi drift: route %s registered in code but missing in api/openapi/openapi.yaml", k))
	}
	for _, k := range staleInSpec {
		errs = append(errs, fmt.Sprintf("openapi drift: route %s declared in api/openapi/openapi.yaml but not registered in code", k))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

func extractRoutes(path string) ([]routeRecord, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	lineComments := map[int]string{}
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			pos := fset.Position(c.Pos())
			lineComments[pos.Line] = strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		}
	}

	httpMethods := map[string]bool{
		"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
	}
	var out []routeRecord
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !httpMethods[sel.Sel.Name] {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		routePath := strings.Trim(lit.Value, `"`)
		line := fset.Position(call.Pos()).Line
		rec := routeRecord{
			file:   path,
			line:   line,
			method: sel.Sel.Name,
			path:   routePath,
		}
		if comment, ok := lineComments[line-1]; ok {
			switch {
			case strings.HasPrefix(comment, "perm:"):
				rec.perm = strings.TrimSpace(strings.TrimPrefix(comment, "perm:"))
			case strings.HasPrefix(comment, "public-protocol:"):
				rec.public = true
			case strings.HasPrefix(comment, "auth-surface:"):
				rec.authSurface = true
			}
		}
		out = append(out, rec)
		return true
	})
	return out, nil
}

func validateRoutes(routes []routeRecord) error {
	var errs []string
	for _, r := range routes {
		if r.public || publicProtocolPaths[r.path] {
			if !publicProtocolPaths[r.path] {
				errs = append(errs, fmt.Sprintf("%s:%d: public-protocol path %q is not in publicProtocolPaths whitelist", r.file, r.line, r.path))
			}
			continue
		}
		if !strings.HasPrefix(r.path, "/v1/") {
			errs = append(errs, fmt.Sprintf("%s:%d: console route %q must start with /v1/<domain>/<seat>", r.file, r.line, r.path))
			continue
		}
		if r.authSurface {
			if !sechttp.IsAuthSurfacePath(r.path) {
				errs = append(errs, fmt.Sprintf("%s:%d: auth-surface route %q missing from authSurfacePrefixes", r.file, r.line, r.path))
			}
			continue
		}
		if r.perm == "" {
			errs = append(errs, fmt.Sprintf("%s:%d: route %s %q missing // perm: <code> annotation", r.file, r.line, r.method, r.path))
			continue
		}
		action, exists := teamdomain.Actions[r.perm]
		if !exists {
			errs = append(errs, fmt.Sprintf("%s:%d: permission %q not registered in teamdomain.Actions", r.file, r.line, r.perm))
			continue
		}
		segments := strings.Split(strings.TrimPrefix(r.path, "/"), "/")
		surfaceSeg := ""
		if len(segments) >= 4 {
			surfaceSeg = segments[3]
		}
		if surfaceSeg == "me" && action.Surface != teamdomain.SurfaceMe {
			errs = append(errs, fmt.Sprintf("%s:%d: /me route %q bound to non-me permission %q", r.file, r.line, r.path, r.perm))
		}
		if surfaceSeg == "admin" && action.Surface != teamdomain.SurfaceAdmin {
			errs = append(errs, fmt.Sprintf("%s:%d: /admin route %q bound to non-admin permission %q", r.file, r.line, r.path, r.perm))
		}
		if strings.Contains(r.path, "/login") || strings.Contains(r.path, "/refresh") || strings.Contains(r.path, "/2fa/verify") {
			if !sechttp.IsAuthSurfacePath(r.path) {
				errs = append(errs, fmt.Sprintf("%s:%d: credential route %q missing from authSurfacePrefixes", r.file, r.line, r.path))
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}
