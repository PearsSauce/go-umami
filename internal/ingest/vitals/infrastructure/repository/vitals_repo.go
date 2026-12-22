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

func (r *VitalsRepo) InsertVitalBatch(ctx context.Context, records []vitalsdomain.VitalRecord) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n := len(records)
	if n == 0 {
		return 0, nil
	}
	rows := db.InsertWebVitalsBatchParams{
		Ids: make([]uuid.UUID, n), WebsiteIds: make([]uuid.UUID, n), SessionIds: make([]uuid.UUID, n),
		Paths: make([]string, n), Metrics: make([]string, n), MetricValues: make([]float64, n),
		Ratings: make([]string, n), NavigationTypes: make([]string, n), Devices: make([]string, n),
		Browsers: make([]string, n), CreatedAt: make([]time.Time, n),
	}
	for i, v := range records {
		rows.Ids[i], rows.WebsiteIds[i], rows.SessionIds[i] = v.ID, v.WebsiteID, v.SessionID
		rows.Paths[i], rows.Metrics[i], rows.MetricValues[i] = v.URLPath, v.MetricName, v.MetricValue
		rows.Ratings[i], rows.NavigationTypes[i] = v.Rating, v.NavigationType
		rows.Devices[i], rows.Browsers[i], rows.CreatedAt[i] = v.Device, v.Browser, v.CreatedAt.UTC()
	}
	return db.New(tx).InsertWebVitalsBatch(ctx, rows)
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
