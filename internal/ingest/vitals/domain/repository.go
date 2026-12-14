package domain

import "context"

// Repository 定义 ingest.vitals 持久化契约；所有实现方法首行必须调用 inTx(ctx)。
type Repository interface {
	InsertVitalBatch(ctx context.Context, records []VitalRecord) error
}
