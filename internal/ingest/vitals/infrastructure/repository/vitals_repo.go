package repository

import (
	"context"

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
