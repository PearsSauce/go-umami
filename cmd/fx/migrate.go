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
	authndomain "umami-go/internal/iam/authn/domain"
	iamsecurity "umami-go/internal/iam/security"
	iamteam "umami-go/internal/iam/team"
	iamuser "umami-go/internal/iam/user"
	userdomain "umami-go/internal/iam/user/domain"
	ingestevent "umami-go/internal/ingest/event"
	eventcmd "umami-go/internal/ingest/event/application/command"
	eventdomain "umami-go/internal/ingest/event/domain"
	ingestrecording "umami-go/internal/ingest/recording"
	ingesttelemetry "umami-go/internal/ingest/telemetry"
	ingestvitals "umami-go/internal/ingest/vitals"
	platformsettings "umami-go/internal/platform/settings"
	workspaceboard "umami-go/internal/workspace/board"
	workspacelink "umami-go/internal/workspace/link"
	workspacesegment "umami-go/internal/workspace/segment"
	workspacewebsite "umami-go/internal/workspace/website"
	websitedomain "umami-go/internal/workspace/website/domain"
	"umami-go/shared/common/idgen"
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
		{Seat: "ingest.recording", FS: ingestrecording.Migrations},
		{Seat: "ingest.telemetry", FS: ingesttelemetry.Migrations},
		{Seat: "analytics.rollup", FS: analyticsrollup.Migrations},
		{Seat: "platform.settings", FS: platformsettings.Migrations},
	}
}

// RunStartupMigrations 在组合根启动阶段按序执行内嵌迁移并校验历史 SHA-256 校验和。
func RunStartupMigrations(pools *dbPools) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	applied, err := database.RunEmbeddedMigrations(ctx, pools.primary, OrderedSeatMigrations())
	if err != nil {
		return err
	}
	slog.Info("embedded database migrations ready", "newly_applied", applied)
	return nil
}

// BootstrapAdminAndDemo 按环境变量幂等初始化首任管理员及可选演示站点数据（仅在显式配置时生效）。
func BootstrapAdminAndDemo(
	txMgr database.TransactionManager,
	users userdomain.Repository,
	sites websitedomain.Repository,
	hasher authndomain.PasswordHasher,
	flusher *eventcmd.FlushEvents,
	rollupUC *rollupcmd.AdvanceWatermarks,
) error {
	username := strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_USERNAME"))
	password := os.Getenv("BOOTSTRAP_ADMIN_PASSWORD")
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
			ID:           adminID,
			Username:     username,
			PasswordHash: passHash,
			Role:         "admin",
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}); err != nil {
		return err
	}
	if createdAdmin {
		slog.Info("bootstrap admin user created", "username", username)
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
	visitors := []uuid.UUID{
		idgen.MustNewV7(), idgen.MustNewV7(), idgen.MustNewV7(), idgen.MustNewV7(),
		idgen.MustNewV7(), idgen.MustNewV7(), idgen.MustNewV7(),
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
			vid := eventdomain.DeriveVisitID(v, ts)
			evType := eventdomain.EventTypePageview
			evName := ""
			if i%5 == 4 {
				evType = eventdomain.EventTypeCustom
				evName = "cta_signup"
			}
			seedEvents = append(seedEvents, eventdomain.NormalizedEvent{
				EventID:        idgen.MustNewV7(),
				WebsiteID:      demoSiteID,
				SaltPeriod:     saltPeriod,
				SessionID:      v,
				VisitID:        vid,
				EventType:      evType,
				URLPath:        paths[(i+dayOffset)%len(paths)],
				ReferrerDomain: refs[(i+dayOffset)%len(refs)],
				Browser:        browsers[i%len(browsers)],
				OS:             "Mac OS",
				Device:         "desktop",
				Country:        "CN",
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
