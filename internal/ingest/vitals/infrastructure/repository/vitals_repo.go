package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	vitalsdomain "umami-go/internal/ingest/vitals/domain"
	"umami-go/internal/ingest/vitals/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// VitalsRepo 实现 ingest.vitals 持久化契约；所有方法首行调用 inTx(ctx)。
type VitalsRepo struct{}

func NewVitalsRepo() *VitalsRepo {
	return &VitalsRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

// InsertVitalBatch 在单事务内以 pgx CopyFrom 批量写入 Core Web Vitals 样本，消除逐行 INSERT 的 N+1 往返。
func (r *VitalsRepo) InsertVitalBatch(ctx context.Context, records []vitalsdomain.VitalRecord) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	rows := make([][]any, 0, len(records))
	for _, rec := range records {
		rows = append(rows, []any{
			rec.ID,
			rec.WebsiteID,
			rec.SessionID,
			rec.URLPath,
			rec.MetricName,
			rec.MetricValue,
			rec.Rating,
			rec.NavigationType,
			rec.Device,
			rec.Browser,
			rec.CreatedAt.UTC(),
		})
	}
	cols := []string{
		"id", "website_id", "session_id", "url_path", "metric_name",
		"metric_value", "rating", "navigation_type", "device", "browser", "created_at",
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"ingest_web_vitals"}, cols, pgx.CopyFromRows(rows))
	if err != nil {
		return fmt.Errorf("copy ingest_web_vitals: %w", err)
	}
	return nil
}

// PurgeWebsiteVitals 在事务内清空指定站点的 Core Web Vitals 样本。
func (r *VitalsRepo) PurgeWebsiteVitals(ctx context.Context, websiteID uuid.UUID) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := db.New(tx).DeleteWebVitalsBySite(ctx, websiteID)
	if err != nil {
		return 0, fmt.Errorf("delete web vitals by site: %w", err)
	}
	return rows, nil
}

// PurgeExpiredVitals 在事务内清理早于 cutoff 的 Core Web Vitals 样本；超表模式下优先整块回收过期分片。
func (r *VitalsRepo) PurgeExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	utcCutoff := cutoff.UTC()
	if _, dropErr := database.DropHypertableChunks(ctx, tx, "ingest_web_vitals", utcCutoff); dropErr != nil {
		return 0, fmt.Errorf("drop expired web vitals chunks: %w", dropErr)
	}
	rows, err := db.New(tx).DeleteExpiredWebVitals(ctx, utcCutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired web vitals: %w", err)
	}
	return rows, nil
}

// CountExpiredVitals 在只读事务内预估早于 cutoff 的待清理 Core Web Vitals 样本行数。
func (r *VitalsRepo) CountExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := db.New(tx).CountExpiredWebVitals(ctx, cutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("count expired web vitals: %w", err)
	}
	return n, nil
}
