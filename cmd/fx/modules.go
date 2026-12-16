package fxapp

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	analyticsexperience "umami-go/internal/analytics/experience"
	analyticsoverview "umami-go/internal/analytics/overview"
	analyticsreport "umami-go/internal/analytics/report"
	analyticsrollup "umami-go/internal/analytics/rollup"
	iamapikey "umami-go/internal/iam/apikey"
	iamauthn "umami-go/internal/iam/authn"
	iamsecurity "umami-go/internal/iam/security"
	iamteam "umami-go/internal/iam/team"
	iamuser "umami-go/internal/iam/user"
	ingestevent "umami-go/internal/ingest/event"
	ingesttelemetry "umami-go/internal/ingest/telemetry"
	ingestvitals "umami-go/internal/ingest/vitals"
	platformhealth "umami-go/internal/platform/health"
	platformmcp "umami-go/internal/platform/mcp"
	platformsettings "umami-go/internal/platform/settings"
	platformwebembed "umami-go/internal/platform/webembed"
	workspaceboard "umami-go/internal/workspace/board"
	workspacelink "umami-go/internal/workspace/link"
	workspacesegment "umami-go/internal/workspace/segment"
	workspacewebsite "umami-go/internal/workspace/website"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// AllModules 是全仓唯一装配清单（规范 §2.4）。
// 书写行号即模块执行顺序与建表依赖顺序，由 cmd/ddlcheck 在构建期计算依赖图强制校验。
var AllModules = fx.Options(
	fx.Provide(
		config.LoadEnv,
		NewPools,
		NewCacheStore,
		NewTransactionManager,
		NewReplicaTransactionManager,
		NewEcho,
		// 跨座窄口适配器（cmd/fx/adapters.go）。
		NewUserCredentialAdapter,
		NewUserPasswordHasherAdapter,
		NewUserSessionRevokerAdapter,
		NewAuthnUserRegistrarAdapter,
		NewOIDCUserProvisionerAdapter,
		NewAuthnRegistrationPolicyAdapter,
		NewAuthnOIDCPolicyAdapter,
		NewAPIKeyUserStatusAdapter,
		NewTeamUserDirectoryAdapter,
		NewTeamWebsitePortAdapter,
		NewWebsiteTeamPermissionAdapter,
		NewWebsiteOwnershipDirectoryAdapter,
		NewWebsiteDataPurgerAdapter,
		NewWebsiteCacheInvalidatorAdapter,
		NewSegmentWebsitePermissionAdapter,
		NewLinkWebsitePermissionAdapter,
		NewBoardWebsitePermissionAdapter,
		NewAuthMiddleware,
		NewCachedWebsiteLookupAdapter,
		NewEventRateLimitAdapter,
		NewTelemetryWebsiteLookupAdapter,
		NewVitalsWebsiteLookupAdapter,
		NewIngestBatchSourceAdapter,
		NewWebsiteTimezoneAdapter,
		NewWebsiteAccessAdapter,
		NewOverviewVisibleWebsitesAdapter,
		NewReportWebsiteAccessAdapter,
		NewExperienceWebsiteAccessAdapter,
		NewExperienceErrorIssueStatusAdapter,
		NewShareSiteAccessAdapter,
		NewWebembedShareReaderAdapter,
		NewWebembedSiteBrandReaderAdapter,
		NewMCPAnalyticsReaderAdapter,
		NewSettingsStepUpVerifierAdapter,
		NewRetentionPurgerAdapter,
	),

	// 1. iam 域：用户与团队表为被引用根，必须排在 authn、apikey 与 workspace 之前。
	iamuser.Module,
	iamteam.Module,
	iamsecurity.Module,
	iamauthn.Module,
	iamapikey.Module,

	// 2. workspace 域：站点引用 iam_users / iam_teams；分段、短链/像素与自定义看板引用 workspace_websites。
	workspacewebsite.Module,
	workspacesegment.Module,
	workspacelink.Module,
	workspaceboard.Module,

	// 3. ingest 域：泳道 1 事件与 CWV 及泳道 3 错误表引用 workspace_websites。
	ingestevent.Module,
	ingestvitals.Module,
	ingesttelemetry.Module,

	// 4. analytics 域：rollup 汇总表引用 workspace_websites 并消费 ingest 水位；overview/report/experience 只读查询其产出。
	analyticsrollup.Module,
	analyticsoverview.Module,
	analyticsreport.Module,
	analyticsexperience.Module,

	// 5. platform 域：运行配置、健康探针、只读 MCP 宿主与单二进制前端/脚本宿主（SPA 回退必须排在业务 API 与 /mcp 之后）。
	platformsettings.Module,
	platformhealth.Module,
	platformmcp.Module,
	platformwebembed.Module,

	// 6. 启动期按 AllModules 顺序执行内嵌迁移并按需引导首任管理员，随后暴露 HTTP 服务。
	fx.Invoke(RunStartupMigrations),
	fx.Invoke(BootstrapAdminAndDemo),
	fx.Invoke(RegisterHTTPServerLifecycle),
)

type dbPools struct {
	primary *pgxpool.Pool
	replica *pgxpool.Pool
}

// NewPools 初始化主库与可选只读副本连接池，并绑定优雅关闭钩子。
func NewPools(lc fx.Lifecycle, env config.EnvConfig) (*dbPools, error) {
	if env.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	ctx := context.Background()
	primary, err := pgxpool.New(ctx, env.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect primary database: %w", err)
	}
	var replica *pgxpool.Pool
	if env.DatabaseReplicaURL != "" {
		replica, err = pgxpool.New(ctx, env.DatabaseReplicaURL)
		if err != nil {
			primary.Close()
			return nil, fmt.Errorf("connect replica database: %w", err)
		}
	}
	lc.Append(fx.Hook{
		OnStop: func(context.Context) error {
			if replica != nil {
				replica.Close()
			}
			primary.Close()
			return nil
		},
	})
	return &dbPools{primary: primary, replica: replica}, nil
}

func NewTransactionManager(pools *dbPools) database.TransactionManager {
	return database.NewPoolManager(pools.primary, pools.replica)
}

func NewReplicaTransactionManager(pools *dbPools) database.ReplicaTransactionManager {
	return database.NewPoolManager(pools.primary, pools.replica)
}

// RegisterHTTPServerLifecycle 使用 Echo v5 标准 http.Server 启动与优雅停机。
func RegisterHTTPServerLifecycle(lc fx.Lifecycle, e *echo.Echo, env config.EnvConfig) {
	srv := &http.Server{
		Addr:    env.ListenAddr,
		Handler: e,
	}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
					slog.Error("http server stopped unexpectedly", "error", err)
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			return srv.Shutdown(ctx)
		},
	})
}
