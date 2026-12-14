package fxapp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"

	authndomain "umami-go/internal/iam/authn/domain"
	authncrypto "umami-go/internal/iam/authn/infrastructure/crypto"
	userdomain "umami-go/internal/iam/user/domain"
	eventdomain "umami-go/internal/ingest/event/domain"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/infrastructure/database"
	"umami-go/shared/infrastructure/http/auth"
)

// 本文件承载全部跨座窄口形状翻译（通则 §1.8、规范 §2.4）。
// 每个适配器仅做类型映射与必要热路径缓存，不编写业务状态分支。

type userCredentialAdapter struct {
	users userdomain.Repository
}

// NewUserCredentialAdapter 将 iam.user 仓储绑定至 iam.authn 消费方声明的窄口。
func NewUserCredentialAdapter(users userdomain.Repository) authndomain.UserCredentialReader {
	return &userCredentialAdapter{users: users}
}

func (a *userCredentialAdapter) FindCredentialByUsername(ctx context.Context, username string) (authndomain.UserCredential, error) {
	u, err := a.users.FindByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return authndomain.UserCredential{}, authndomain.ErrUserNotFound
		}
		return authndomain.UserCredential{}, err
	}
	return authndomain.UserCredential{
		UserID:       u.ID,
		Username:     u.Username,
		PasswordHash: u.PasswordHash,
		Role:         u.Role,
		Disabled:     u.Disabled,
	}, nil
}

type tokenVerifierAdapter struct {
	verifier *authncrypto.Verifier
}

// NewAuthMiddleware 将 iam.authn.Verifier 绑定至 shared/http/auth 鉴权中间件。
func NewAuthMiddleware(v *authncrypto.Verifier) echo.MiddlewareFunc {
	return auth.Middleware(&tokenVerifierAdapter{verifier: v})
}

func (a *tokenVerifierAdapter) Verify(ctx context.Context, rawToken string, now time.Time) (auth.Principal, error) {
	claims, err := a.verifier.VerifyActiveToken(ctx, rawToken, now)
	if err != nil {
		return auth.Principal{}, err
	}
	return auth.Principal{
		ID:        claims.PrincipalID,
		SessionNo: claims.SessionNo,
		ClientID:  claims.ClientID,
		Role:      claims.Role,
	}, nil
}

type cachedSiteEntry struct {
	exists    bool
	expiresAt time.Time
}

type websiteLookupAdapter struct {
	txMgr database.TransactionManager
	sites websitedomain.Repository
	mu    sync.RWMutex
	cache map[uuid.UUID]cachedSiteEntry
	ttl   time.Duration
}

// NewWebsiteLookupAdapter 将 workspace.website 绑定至 ingest.event 窄口，
// 以 60 秒短缓存隔离采集热路径，避免 /api/send 每次请求同步开数据库事务（规范 §4.3）。
func NewWebsiteLookupAdapter(txMgr database.TransactionManager, sites websitedomain.Repository) eventdomain.WebsiteLookup {
	return &websiteLookupAdapter{
		txMgr: txMgr,
		sites: sites,
		cache: make(map[uuid.UUID]cachedSiteEntry),
		ttl:   60 * time.Second,
	}
}

func (a *websiteLookupAdapter) ExistsActive(ctx context.Context, websiteID uuid.UUID) (bool, error) {
	now := time.Now().UTC()
	a.mu.RLock()
	if entry, ok := a.cache[websiteID]; ok && now.Before(entry.expiresAt) {
		a.mu.RUnlock()
		return entry.exists, nil
	}
	a.mu.RUnlock()

	var exists bool
	err := database.RunReadTx(ctx, a.txMgr, func(txCtx context.Context) error {
		_, findErr := a.sites.FindByID(txCtx, websiteID)
		if errors.Is(findErr, websitedomain.ErrWebsiteNotFound) {
			exists = false
			return nil
		}
		if findErr != nil {
			return findErr
		}
		exists = true
		return nil
	})
	if err != nil {
		return false, err
	}

	a.mu.Lock()
	a.cache[websiteID] = cachedSiteEntry{
		exists:    exists,
		expiresAt: now.Add(a.ttl),
	}
	a.mu.Unlock()
	return exists, nil
}
