package auth

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	"umami-go/shared/common/apperr"
	"umami-go/shared/infrastructure/http/response"
)

const (
	principalContextKey     = "auth_principal"
	sessionCookieName       = "umami_access"
	ScopeAdminAnalyticsRead = "admin:analytics:read"
)

type stdPrincipalKey struct{}

// Principal 表示经实时会话归属或 API Key 核验通过的当前调用主体。
type Principal struct {
	ID                uuid.UUID
	SessionNo         string
	ClientID          string
	Role              string
	AuthKind          string
	Scopes            []string
	AllowedWebsiteIDs []uuid.UUID
}

// IsInteractiveAdmin 判定主体是否为交互式登录的平台管理员；API Key 不得越权进入管理面或写操作巡检。
func (p Principal) IsInteractiveAdmin() bool {
	return p.Role == "admin" && p.AuthKind != "apikey"
}

// CanAdminAnalyticsInspect 判定主体是否为显式授权 admin:analytics:read 的在职平台管理员只读 API Key。
// 实时校验 Role == "admin"，管理员一旦降级为普通用户，既有巡检密钥立即失效。
func (p Principal) CanAdminAnalyticsInspect() bool {
	return p.Role == "admin" && p.AuthKind == "apikey" && p.HasScope(ScopeAdminAnalyticsRead)
}

// AllowsWebsite 校验目标站点是否在 API Key 站点白名单范围内；交互式会话或未配置白名单的密钥默认放行。
func (p Principal) AllowsWebsite(websiteID uuid.UUID) bool {
	if p.AuthKind != "apikey" || len(p.AllowedWebsiteIDs) == 0 {
		return true
	}
	for _, allowed := range p.AllowedWebsiteIDs {
		if allowed == websiteID {
			return true
		}
	}
	return false
}

// WithPrincipal 将已核验主体绑定至标准 context，供下游跨座只读巡检适配器识别平台管理员身份。
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, stdPrincipalKey{}, p)
}

// PrincipalFromStdContext 从标准 context 提取已核验主体。
func PrincipalFromStdContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	p, ok := ctx.Value(stdPrincipalKey{}).(Principal)
	return p, ok && p.ID != uuid.Nil
}

// IsAdminInspect 判断当前请求上下文主体是否为正在巡检的交互式平台管理员，且主体 ID 与调用入参一致。
func IsAdminInspect(ctx context.Context, principalID uuid.UUID) bool {
	p, ok := PrincipalFromStdContext(ctx)
	return ok && p.ID == principalID && p.IsInteractiveAdmin()
}

// IsAdminReadInspect 判断当前请求主体是否具备跨租户只读分析巡检权限（交互式平台管理员或显式授权 admin:analytics:read 的管理员 API Key）。
// 严禁用于任何写操作或管理面变更端点。
func IsAdminReadInspect(ctx context.Context, principalID uuid.UUID) bool {
	p, ok := PrincipalFromStdContext(ctx)
	return ok && p.ID == principalID && (p.IsInteractiveAdmin() || p.CanAdminAnalyticsInspect())
}

// IsAdminAnalyticsKey 判断当前请求主体是否为显式授权全站只读巡检的管理员 API Key。
func IsAdminAnalyticsKey(ctx context.Context, principalID uuid.UUID) bool {
	p, ok := PrincipalFromStdContext(ctx)
	return ok && p.ID == principalID && p.CanAdminAnalyticsInspect()
}

// IsWebsiteAllowed 校验目标站点是否满足当前上下文 API Key 的站点白名单约束；
// 需与用户/团队归属或管理员只读巡检权限取交集，确保白名单只能收敛授权而不能越权放大。
func IsWebsiteAllowed(ctx context.Context, principalID, websiteID uuid.UUID) bool {
	p, ok := PrincipalFromStdContext(ctx)
	if !ok || p.ID != principalID {
		return true
	}
	return p.AllowsWebsite(websiteID)
}

// HasScope 校验调用主体是否拥有目标作用域：交互式 JWT 会话默认放行，API Key 必须显式包含对应 scope。
func (p Principal) HasScope(required string) bool {
	if p.AuthKind != "apikey" {
		return true
	}
	for _, s := range p.Scopes {
		if s == required {
			return true
		}
	}
	return false
}

// TokenVerifier 由 shared 声明基础设施窄口，由 cmd/fx/adapters.go 绑定至 iam.authn.Verifier。
// 遵循通则 §1.3：shared 不得 import 任何业务域，也不含业务判断。
type TokenVerifier interface {
	Verify(ctx context.Context, rawToken string, now time.Time) (Principal, error)
}

// PrincipalFromContext 从 Echo 上下文提取已核验主体。
func PrincipalFromContext(c *echo.Context) (Principal, bool) {
	p, ok := c.Get(principalContextKey).(Principal)
	return p, ok && p.ID != uuid.Nil
}

// Middleware 强制校验 Bearer 令牌或 Host-Only Cookie，并通过 TokenVerifier 执行三元会话归属实时核验。
func Middleware(verifier TokenVerifier) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			raw := extractBearerOrCookie(c)
			if raw == "" {
				return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, nil))
			}
			principal, err := verifier.Verify(c.Request().Context(), raw, time.Now().UTC())
			if err != nil {
				return response.FailErr(c, apperr.New(apperr.CodeUnauthorized, err))
			}
			c.Set(principalContextKey, principal)
			c.SetRequest(c.Request().WithContext(WithPrincipal(c.Request().Context(), principal)))
			return next(c)
		}
	}
}

func extractBearerOrCookie(c *echo.Context) string {
	hdr := strings.TrimSpace(c.Request().Header.Get(echo.HeaderAuthorization))
	if len(hdr) > 7 && strings.EqualFold(hdr[:7], "Bearer ") {
		return strings.TrimSpace(hdr[7:])
	}
	cookie, err := c.Cookie(sessionCookieName)
	if err == nil && strings.TrimSpace(cookie.Value) != "" {
		return strings.TrimSpace(cookie.Value)
	}
	return ""
}
