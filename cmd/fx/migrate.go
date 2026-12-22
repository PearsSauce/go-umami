package fxapp

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	analyticsrollup "umami-go/internal/analytics/rollup"
	rollupcmd "umami-go/internal/analytics/rollup/application/command"
	iamapikey "umami-go/internal/iam/apikey"
	iamauthn "umami-go/internal/iam/authn"
	authncmd "umami-go/internal/iam/authn/application/command"
	authndomain "umami-go/internal/iam/authn/domain"
	iamsecurity "umami-go/internal/iam/security"
	iamteam "umami-go/internal/iam/team"
	iamuser "umami-go/internal/iam/user"
	userdomain "umami-go/internal/iam/user/domain"
	ingestevent "umami-go/internal/ingest/event"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	ingesttelemetry "umami-go/internal/ingest/telemetry"
	ingestvitals "umami-go/internal/ingest/vitals"
	platformsettings "umami-go/internal/platform/settings"
	workspaceboard "umami-go/internal/workspace/board"
	workspacelink "umami-go/internal/workspace/link"
	workspacesegment "umami-go/internal/workspace/segment"
	workspacewebsite "umami-go/internal/workspace/website"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// OrderedSeatMigrations 返回与 AllModules 严格一致的建表迁移清单（规范 §2.4、§8.2）。
func OrderedSeatMigrations() []database.SeatMigrations {
	return []database.SeatMigrations{
		{Seat: "iam.user", FS: iamuser.Migrations},
		{Seat: "iam.team", FS: iamteam.Migrations},
		{Seat: "iam.security", FS: iamsecurity.Migrations},
		{Seat: "iam.authn", FS: iamauthn.Migrations},
		{Seat: "iam.apikey", FS: iamapikey.Migrations},
		{Seat: "workspace.website", FS: workspacewebsite.Migrations},
		{Seat: "workspace.segment", FS: workspacesegment.Migrations},
		{Seat: "workspace.link", FS: workspacelink.Migrations},
		{Seat: "workspace.board", FS: workspaceboard.Migrations},
		{Seat: "ingest.event", FS: ingestevent.Migrations},
		{Seat: "ingest.vitals", FS: ingestvitals.Migrations},
		{Seat: "ingest.telemetry", FS: ingesttelemetry.Migrations},
		{Seat: "analytics.rollup", FS: analyticsrollup.Migrations},
		{Seat: "platform.settings", FS: platformsettings.Migrations},
	}
}

// RunStartupMigrations 在组合根启动阶段按序执行内嵌迁移并校验历史 SHA-256 校验和。
func RunStartupMigrations(pools *dbPools) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	seats := OrderedSeatMigrations()
	applied, err := database.RunEmbeddedMigrations(ctx, pools.primary, seats)
	if err != nil {
		return err
	}
	slog.Info("embedded database migrations ready", "newly_applied", applied)
	// 条件迁移已登记时，后装扩展不会触发转换。启动只提示，存量数据搬迁由维护命令显式执行。
	report, err := database.CheckDatabaseUpgrade(ctx, pools.primary, seats)
	if err != nil {
		slog.Warn("database capability check failed, run umami-server db check", "error", err)
	} else if !report.Ready {
		slog.Warn("database requires maintenance, run umami-server db check", "timescale_version", report.TimescaleVersion)
	}
	return nil
}

// BootstrapSigningKey 在迁移完成后、HTTP 监听启动前装载或幂等生成持久化 ES256 活跃签发密钥。
// 先执行生产安全校验，防止 prod 模式下误用占位 FIELD_ENCRYPTION_KEY 落盘私钥密文。
func BootstrapSigningKey(env config.EnvConfig, ensureKey *authncmd.EnsureActiveSigningKey) error {
	if err := env.ValidateProductionSafety(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	kid, err := ensureKey.Handle(ctx)
	if err != nil {
		return err
	}
	slog.Info("active es256 signing key ready", "kid", kid)
	return nil
}

// BootstrapAdminAndDemo 按环境变量幂等初始化首任管理员及可选演示站点数据。
// 生产模式（APP_ENV=prod，默认）强校核心密钥并彻底禁用任何演示账号与演示站点引导。
func BootstrapAdminAndDemo(
	env config.EnvConfig,
	txMgr database.TransactionManager,
	users userdomain.Repository,
	sites websitedomain.Repository,
	hasher authndomain.PasswordHasher,
	flusher *eventcmd.FlushEvents,
	rollupUC *rollupcmd.AdvanceWatermarks,
) error {
	if err := env.ValidateProductionSafety(); err != nil {
		return err
	}
	slog.Info("runtime environment initialized",
		"app_env", env.AppEnv,
		"trusted_proxy_cidrs", len(env.TrustedProxyCIDRs),
		"trusted_client_ip_headers", env.TrustedClientIPHeaders,
	)

	username := strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_USERNAME"))
	password := os.Getenv("BOOTSTRAP_ADMIN_PASSWORD")
	adminEmail := strings.ToLower(strings.TrimSpace(env.BootstrapAdminEmail))
	if username == "" || password == "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var adminID uuid.UUID
	createdAdmin := false
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		existing, err := users.FindByUsername(txCtx, username)
		if err == nil {
			adminID = existing.ID
			// 幂等补齐首任管理员邮箱（仅原邮箱为空时写入），便于青桔通行证首次登录按已验证邮箱无缝认领。
			if adminEmail != "" && strings.TrimSpace(existing.Email) == "" {
				if pErr := users.UpdateUserProfile(txCtx, existing.ID, "", adminEmail, true, "", time.Now().UTC()); pErr != nil {
					return pErr
				}
			}
			return nil
		}
		if !errors.Is(err, userdomain.ErrUserNotFound) {
			return err
		}
		passHash, hErr := hasher.Hash(password)
		if hErr != nil {
			return hErr
		}
		now := time.Now().UTC()
		newID, idErr := userdomain.NewUserID()
		if idErr != nil {
			return idErr
		}
		adminID = newID
		createdAdmin = true
		return users.Create(txCtx, userdomain.User{
			ID:            adminID,
			Username:      username,
			PasswordHash:  passHash,
			Role:          "admin",
			Email:         adminEmail,
			EmailVerified: adminEmail != "",
			CreatedAt:     now,
			UpdatedAt:     now,
		})
	}); err != nil {
		return err
	}
	if createdAdmin {
		slog.Info("bootstrap admin user created", "username", username)
	}

	if env.IsProd() {
		if os.Getenv("BOOTSTRAP_DEMO_SEED") == "true" {
			slog.Warn("ignoring BOOTSTRAP_DEMO_SEED in prod mode")
		}
		return nil
	}
	if os.Getenv("BOOTSTRAP_DEMO_SEED") != "true" {
		return nil
	}

	// 幂等初始化演示协作成员账号 analyst，便于在浏览器联调多角色团队协作与只读权限边界。
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		if _, findErr := users.FindByUsername(txCtx, "analyst"); findErr == nil {
			return nil
		} else if !errors.Is(findErr, userdomain.ErrUserNotFound) {
			return findErr
		}
		passHash, hErr := hasher.Hash("UmamiAnalyst2026!")
		if hErr != nil {
			return hErr
		}
		now := time.Now().UTC()
		analystID, idErr := userdomain.NewUserID()
		if idErr != nil {
			return idErr
		}
		return users.Create(txCtx, userdomain.User{
			ID:           analystID,
			Username:     "analyst",
			PasswordHash: passHash,
			Role:         "user",
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		return err
	}

	var demoSiteID uuid.UUID
	needSeedEvents := false
	const demoShareSlug = "umami-go-demo"
	if err := database.RunTx(ctx, txMgr, func(txCtx context.Context) error {
		existingSites, err := sites.ListByUser(txCtx, adminID, 10, 0)
		if err != nil {
			return err
		}
		if len(existingSites) > 0 {
			demoSiteID = existingSites[0].ID
			if _, shareLookupErr := sites.FindByShareID(txCtx, demoShareSlug); errors.Is(shareLookupErr, websitedomain.ErrWebsiteNotFound) {
				if existingSites[0].ShareID == "" {
					if _, shareErr := sites.SetShareID(txCtx, existingSites[0].ID, adminID, demoShareSlug, time.Now().UTC()); shareErr != nil {
						return shareErr
					}
				}
			}
			return nil
		}
		now := time.Now().UTC()
		site, err := websitedomain.NewWebsite(idgen.MustNewV7(), adminID, nil, "Umami Go 演示站点", "demo.umami.local", "Asia/Shanghai", now)
		if err != nil {
			return err
		}
		if err := sites.Create(txCtx, site); err != nil {
			return err
		}
		if _, err := sites.SetShareID(txCtx, site.ID, adminID, demoShareSlug, now); err != nil {
			return err
		}
		demoSiteID = site.ID
		needSeedEvents = true
		return nil
	}); err != nil {
		return err
	}

	if !needSeedEvents {
		return nil
	}

	now := time.Now().UTC()
	saltPeriod := eventdomain.MonthSaltPeriod(now)
	type seedGeo struct {
		country string
		region  string
		city    string
		lat     float64
		lng     float64
	}
	visitors := []struct {
		id  uuid.UUID
		geo seedGeo
	}{
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "浙江", city: "杭州", lat: 30.2875, lng: 120.1536}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "浙江", city: "杭州", lat: 30.2875, lng: 120.1536}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "北京", city: "北京", lat: 39.9050, lng: 116.4053}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "上海", city: "上海", lat: 31.2317, lng: 121.4726}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "广东", city: "深圳", lat: 22.5431, lng: 114.0579}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "江苏", city: "南京", lat: 32.0415, lng: 118.7674}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "CN", region: "四川", city: "成都", lat: 30.6570, lng: 104.0665}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "US", region: "California", city: "San Francisco", lat: 37.7749, lng: -122.4194}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "US", region: "New York", city: "New York", lat: 40.7128, lng: -74.0060}},
		{id: idgen.MustNewV7(), geo: seedGeo{country: "JP", region: "Tokyo", city: "东京", lat: 35.6762, lng: 139.6503}},
	}
	paths := []string{"/", "/pricing", "/docs/getting-started", "/blog/timescaledb-uv", "/features"}
	refs := []string{"", "github.com", "news.ycombinator.com", "google.com", ""}
	browsers := []string{"chrome", "safari", "firefox", "edge-chromium"}
	utms := []string{"github", "launch", "organic", ""}

	var seedEvents []eventdomain.NormalizedEvent
	for dayOffset := 6; dayOffset >= 0; dayOffset-- {
		dayBase := now.Truncate(time.Hour).Add(-time.Duration(dayOffset*24) * time.Hour)
		for i := 0; i < 14; i++ {
			ts := dayBase.Add(-time.Duration(i%8) * time.Hour)
			if dayOffset == 0 && i < 4 {
				// 近 10 分钟内实时事件，供 /active 实时活跃展示。
				ts = now.Add(-time.Duration(i*2+1) * time.Minute)
			}
			v := visitors[(i+dayOffset)%len(visitors)]
			vid := eventdomain.DeriveVisitID(v.id, ts)
			evType := eventdomain.EventTypePageview
			evName := ""
			if i%5 == 4 {
				evType = eventdomain.EventTypeCustom
				evName = "cta_signup"
			}
			latVal, lngVal := v.geo.lat, v.geo.lng
			seedEvents = append(seedEvents, eventdomain.NormalizedEvent{
				EventID:        idgen.MustNewV7(),
				WebsiteID:      demoSiteID,
				SaltPeriod:     saltPeriod,
				SessionID:      v.id,
				VisitID:        vid,
				EventType:      evType,
				URLPath:        paths[(i+dayOffset)%len(paths)],
				ReferrerDomain: refs[(i+dayOffset)%len(refs)],
				Browser:        browsers[i%len(browsers)],
				OS:             "Mac OS",
				Device:         "desktop",
				Country:        v.geo.country,
				Region:         v.geo.region,
				City:           v.geo.city,
				Latitude:       &latVal,
				Longitude:      &lngVal,
				UTMSource:      utms[i%len(utms)],
				EventName:      evName,
				CreatedAt:      ts,
			})
		}
	}

	if _, err := flusher.Handle(ctx, seedEvents); err != nil {
		return err
	}
	if _, err := rollupUC.Handle(ctx, 50); err != nil {
		return err
	}
	slog.Info("bootstrap demo site and rollup events seeded", "website_id", demoSiteID.String(), "events", len(seedEvents))
	return nil
}
