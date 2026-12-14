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
	principalContextKey = "auth_principal"
	sessionCookieName   = "umami_access"
)

// Principal 表示经实时会话归属或 API Key 核验通过的当前调用主体。
type Principal struct {
	ID        uuid.UUID
	SessionNo string
	ClientID  string
	Role      string
	AuthKind  string
	Scopes    []string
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
