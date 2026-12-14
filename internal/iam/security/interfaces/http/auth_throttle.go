package http

import "strings"

// authSurfacePrefixes 显式列举全部接受凭据且不要求已登录的公开认证面端点前缀（规范 §7.5）。
// 任何新增公开验凭据路由必须在同一次提交登记于此，由 cmd/routecheck 在构建期强制核对。
// 明确不纳入此名单的三类：登出（logout）、已登录态轮询、公开数据采集泳道（由采集限流器独立治理）。
var authSurfacePrefixes = []string{
	"/v1/iam/authn/me/login",
	"/v1/iam/authn/me/refresh",
	"/v1/iam/security/me/2fa/verify",
	"/v1/workspace/website/public/share-auth",
}

// AuthSurfacePrefixes 返回认证面限流前缀副本，供中间件与构建期自检读取。
func AuthSurfacePrefixes() []string {
	out := make([]string, len(authSurfacePrefixes))
	copy(out, authSurfacePrefixes)
	return out
}

// IsAuthSurfacePath 判断给定请求路径是否落入认证面限流覆盖范围。
func IsAuthSurfacePath(path string) bool {
	for _, prefix := range authSurfacePrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
