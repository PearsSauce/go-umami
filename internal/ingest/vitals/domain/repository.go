package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository 定义 ingest.vitals 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	InsertVitalBatch(ctx context.Context, records []VitalRecord) (int64, error)
}

// VitalsPurger 定义按站点重置、按保留期清理与预估 Core Web Vitals 样本的事务内仓储窄口。
type VitalsPurger interface {
	PurgeWebsiteVitals(ctx context.Context, websiteID uuid.UUID) (int64, error)
	PurgeExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error)
	CountExpiredVitals(ctx context.Context, cutoff time.Time) (int64, error)
}
