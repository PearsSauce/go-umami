package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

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

func (r *VitalsRepo) InsertVitalBatch(ctx context.Context, records []vitalsdomain.VitalRecord) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	q := db.New(tx)
	for _, rec := range records {
		if err := q.InsertWebVital(ctx, db.InsertWebVitalParams{
			ID:             rec.ID,
			WebsiteID:      rec.WebsiteID,
			SessionID:      rec.SessionID,
			UrlPath:        rec.URLPath,
			MetricName:     rec.MetricName,
			MetricValue:    rec.MetricValue,
			Rating:         rec.Rating,
			NavigationType: rec.NavigationType,
			Device:         rec.Device,
			Browser:        rec.Browser,
			CreatedAt:      rec.CreatedAt.UTC(),
		}); err != nil {
			return err
		}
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
