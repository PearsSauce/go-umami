package command

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/shared/infrastructure/config"
	"umami-go/shared/infrastructure/database"
)

// SettingsStore 维护运行时动态配置的内存无锁快照：后台保存即立即刷新，另有 15 秒周期复读兜底（规范 §11.2）。
type SettingsStore struct {
	tx      database.TransactionManager
	repo    settingsdomain.Repository
	stepUp  settingsdomain.StepUpVerifier
	current atomic.Pointer[settingsdomain.RuntimeSettings]

	mu     sync.Mutex
	stopCh chan struct{}
	doneCh chan struct{}
}

func NewSettingsStore(
	tx database.TransactionManager,
	repo settingsdomain.Repository,
	stepUp settingsdomain.StepUpVerifier,
) *SettingsStore {
	s := &SettingsStore{
		tx:     tx,
		repo:   repo,
		stepUp: stepUp,
	}
	def := settingsdomain.DefaultRuntimeSettings()
	s.current.Store(&def)
	return s
}

// Source 暴露符合通则 §10.2 的动态配置读取口（func() RuntimeSettings），严禁调用方缓存返回值。
func (s *SettingsStore) Source() config.Source[settingsdomain.RuntimeSettings] {
	return func() settingsdomain.RuntimeSettings {
		ptr := s.current.Load()
		if ptr == nil {
			return settingsdomain.DefaultRuntimeSettings()
		}
		cp := *ptr
		cp.AllowedWebhookDomains = append([]string(nil), ptr.AllowedWebhookDomains...)
		return cp
	}
}

// Reload 在只读事务内重读 platform_settings 表并原子替换内存快照。
func (s *SettingsStore) Reload(ctx context.Context) (settingsdomain.RuntimeSettings, error) {
	var rows []settingsdomain.SettingRow
	if err := database.RunReadTx(ctx, s.tx, func(txCtx context.Context) error {
		r, err := s.repo.ListAllSettings(txCtx)
		if err != nil {
			return err
		}
		rows = r
		return nil
	}); err != nil {
		return settingsdomain.RuntimeSettings{}, err
	}
	merged := settingsdomain.MergeRows(rows)
	s.current.Store(&merged)
	return merged, nil
}

// Start 启动 15 秒周期复读协程并在启动时尽力完成一次首读。
func (s *SettingsStore) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopCh != nil {
		return
	}
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if _, err := s.Reload(ctx); err != nil {
		slog.Warn("initial runtime settings load skipped, using defaults", "error", err)
	}
	cancel()

	go s.loop(s.stopCh, s.doneCh)
}

func (s *SettingsStore) Stop(ctx context.Context) error {
	s.mu.Lock()
	stopCh := s.stopCh
	doneCh := s.doneCh
	s.stopCh = nil
	s.doneCh = nil
	s.mu.Unlock()

	if stopCh == nil {
		return nil
	}
	close(stopCh)
	select {
	case <-doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *SettingsStore) loop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(settingsdomain.RefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if _, err := s.Reload(ctx); err != nil {
				slog.Warn("periodic runtime settings reload failed", "error", err)
			}
			cancel()
		}
	}
}

type UpdateSettingsInput struct {
	ActorID       uuid.UUID
	ActorRole     string
	ConfirmHeader string
	StepUpTicket  string
	Settings      settingsdomain.RuntimeSettings
}

// HandleUpdateSettings 强校管理员角色、X-Umami-Confirm 确认头与可选/强制 X-Umami-Step-Up 一次性票，
// 单事务持久化后于事务外立即刷新内存快照（规范 §4.4 & §11.2）。
func (s *SettingsStore) HandleUpdateSettings(ctx context.Context, in UpdateSettingsInput) (settingsdomain.RuntimeSettings, error) {
	if in.ActorRole != "admin" {
		return settingsdomain.RuntimeSettings{}, settingsdomain.ErrAdminRequired
	}
	if in.ConfirmHeader != "platform.settings.write" {
		return settingsdomain.RuntimeSettings{}, settingsdomain.ErrConfirmRequired
	}
	validated, err := settingsdomain.ValidateRuntimeSettings(in.Settings)
	if err != nil {
		return settingsdomain.RuntimeSettings{}, err
	}

	now := time.Now().UTC()
	rows, err := settingsdomain.ToRows(validated, now)
	if err != nil {
		return settingsdomain.RuntimeSettings{}, err
	}

	if err := database.RunTx(ctx, s.tx, func(txCtx context.Context) error {
		curRows, lErr := s.repo.ListAllSettings(txCtx)
		if lErr != nil {
			return lErr
		}
		curCfg := settingsdomain.MergeRows(curRows)
		if s.stepUp != nil {
			has2FA, hErr := s.stepUp.HasActive2FA(txCtx, in.ActorID)
			if hErr != nil {
				return hErr
			}
			// 当管理员已启用 2FA 且开启了管理写入二次确认开关，或显式提交了 Step-Up 票据时，在同一事务内原子核验认领。
			if (has2FA && curCfg.RequireStepUpForAdminWrites) || in.StepUpTicket != "" {
				if in.StepUpTicket == "" {
					return settingsdomain.ErrStepUpRequired
				}
				ok, cErr := s.stepUp.ConsumeStepUp(txCtx, in.ActorID, "platform.settings.write", in.StepUpTicket, now)
				if cErr != nil {
					return cErr
				}
				if !ok {
					return settingsdomain.ErrStepUpRequired
				}
			}
		}
		return s.repo.UpsertSettings(txCtx, rows)
	}); err != nil {
		return settingsdomain.RuntimeSettings{}, err
	}

	// 收尾动作严格置于事务外：保存成功即刻刷新全进程动态读取口快照（规范 §4.4 & §11.2）。
	validated.UpdatedAt = now
	s.current.Store(&validated)
	return validated, nil
}
