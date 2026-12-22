package fxapp

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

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
	healthdomain "umami-go/internal/platform/health/domain"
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
		NewAdvisoryLocker,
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
		NewWebsiteLifecycleAdapter,
		NewVitalsWebsiteLifecycleAdapter,
		NewTelemetryWebsiteLifecycleAdapter,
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
		NewProductionRetentionPurgerAdapter,
		NewHealthDatabasePingerAdapter,
		NewHealthRuntimeSource,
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

	// 6. 启动期按 AllModules 顺序执行内嵌迁移、装载持久化 ES256 签名密钥并按需引导首任管理员，随后暴露 HTTP 服务。
	fx.Invoke(RunStartupMigrations),
	fx.Invoke(BootstrapSigningKey),
	fx.Invoke(BootstrapAdminAndDemo),
	fx.Invoke(RegisterHTTPServerLifecycle),
)

type dbPools struct {
	primary *pgxpool.Pool
	replica *pgxpool.Pool
}

// NewPools 初始化主库与可选只读副本连接池（显式设置上下限与生命周期），并绑定优雅关闭钩子。
func NewPools(lc fx.Lifecycle, env config.EnvConfig) (*dbPools, error) {
	if env.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	ctx := context.Background()
	primaryCfg, err := buildPoolConfig(env.DatabaseURL, env.DBMaxConns, env.DBMinConns, env)
	if err != nil {
		return nil, fmt.Errorf("parse primary database config: %w", err)
	}
	primary, err := pgxpool.NewWithConfig(ctx, primaryCfg)
	if err != nil {
		return nil, fmt.Errorf("connect primary database: %w", err)
	}
	var replica *pgxpool.Pool
	if env.DatabaseReplicaURL != "" {
		repMax := env.DBReplicaMaxConns
		if repMax <= 0 {
			repMax = 15
		}
		repMin := env.DBMinConns
		if repMin > repMax {
			repMin = repMax
		}
		replicaCfg, err := buildPoolConfig(env.DatabaseReplicaURL, repMax, repMin, env)
		if err != nil {
			primary.Close()
			return nil, fmt.Errorf("parse replica database config: %w", err)
		}
		replica, err = pgxpool.NewWithConfig(ctx, replicaCfg)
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

func buildPoolConfig(dsn string, maxConns, minConns int32, env config.EnvConfig) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if maxConns <= 0 {
		maxConns = 25
	}
	if minConns < 0 {
		minConns = 2
	}
	if minConns > maxConns {
		minConns = maxConns
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = minConns
	if env.DBConnMaxLifetime > 0 {
		cfg.MaxConnLifetime = env.DBConnMaxLifetime
	} else {
		cfg.MaxConnLifetime = 30 * time.Minute
	}
	if env.DBConnMaxIdleTime > 0 {
		cfg.MaxConnIdleTime = env.DBConnMaxIdleTime
	} else {
		cfg.MaxConnIdleTime = 5 * time.Minute
	}
	if env.DBHealthCheckPeriod > 0 {
		cfg.HealthCheckPeriod = env.DBHealthCheckPeriod
	} else {
		cfg.HealthCheckPeriod = 30 * time.Second
	}
	return cfg, nil
}

func NewTransactionManager(pools *dbPools) database.TransactionManager {
	return database.NewPoolManager(pools.primary, pools.replica)
}

func NewReplicaTransactionManager(pools *dbPools) database.ReplicaTransactionManager {
	return database.NewPoolManager(pools.primary, pools.replica)
}

func NewAdvisoryLocker(pools *dbPools) database.AdvisoryLocker {
	return database.NewPoolManager(pools.primary, pools.replica)
}

type healthDBPinger struct {
	pools *dbPools
}

func (p *healthDBPinger) PingPrimary(ctx context.Context) error {
	if p == nil || p.pools == nil || p.pools.primary == nil {
		return fmt.Errorf("primary pool uninitialized")
	}
	return p.pools.primary.Ping(ctx)
}

func (p *healthDBPinger) PingReplica(ctx context.Context) (bool, error) {
	if p == nil || p.pools == nil || p.pools.replica == nil {
		return false, nil
	}
	return true, p.pools.replica.Ping(ctx)
}

// NewHealthDatabasePingerAdapter 将组合根数据库连接池绑定至 platform.health 只读探测窄口。
func NewHealthDatabasePingerAdapter(pools *dbPools) healthdomain.DatabasePinger {
	return &healthDBPinger{pools: pools}
}

// RegisterHTTPServerLifecycle 使用 Echo v5 标准 http.Server 启动与优雅停机，并显式设置连接超时防慢连接耗尽资源。
// 停机时先将健康探针置为 draining（503），再停止接客与排空在途 HTTP 请求，随后按 Fx LIFO 顺序排空后台协程与关闭连接池。
func RegisterHTTPServerLifecycle(
	lc fx.Lifecycle,
	e *echo.Echo,
	env config.EnvConfig,
	drainCtrl healthdomain.DrainStateController,
) {
	readHeaderTimeout := env.HTTPReadHeaderTimeout
	if readHeaderTimeout <= 0 {
		readHeaderTimeout = 10 * time.Second
	}
	readTimeout := env.HTTPReadTimeout
	if readTimeout <= 0 {
		readTimeout = 30 * time.Second
	}
	writeTimeout := env.HTTPWriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = 60 * time.Second
	}
	idleTimeout := env.HTTPIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 120 * time.Second
	}
	srv := &http.Server{
		Addr:              env.ListenAddr,
		Handler:           e,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    1 << 20,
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
			if drainCtrl != nil {
				drainCtrl.MarkDraining()
			}
			return srv.Shutdown(ctx)
		},
	})
}
