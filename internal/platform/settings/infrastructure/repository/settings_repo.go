package repository

import (
	"context"

	settingsdomain "umami-go/internal/platform/settings/domain"
	"umami-go/internal/platform/settings/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// SettingsRepo 实现 platform.settings 持久化契约；所有方法首行调用 inTx(ctx)。
type SettingsRepo struct{}

func NewSettingsRepo() *SettingsRepo {
	return &SettingsRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *SettingsRepo) ListAllSettings(ctx context.Context) ([]settingsdomain.SettingRow, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(tx).ListAllSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]settingsdomain.SettingRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, settingsdomain.SettingRow{
			Key:         row.Key,
			ValueJSON:   row.ValueJson,
			Description: row.Description,
			UpdatedAt:   row.UpdatedAt,
		})
	}
	return out, nil
}

func (r *SettingsRepo) UpsertSettings(ctx context.Context, rows []settingsdomain.SettingRow) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	q := db.New(tx)
	for _, row := range rows {
		if err := q.UpsertSetting(ctx, db.UpsertSettingParams{
			Key:         row.Key,
			ValueJson:   row.ValueJSON,
			Description: row.Description,
			UpdatedAt:   row.UpdatedAt.UTC(),
		}); err != nil {
			return err
		}
	}
	return nil
}
