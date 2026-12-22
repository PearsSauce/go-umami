package repository

import (
	"context"

	"umami-go/internal/platform/health/domain"
	"umami-go/internal/platform/health/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

type Runtime struct{}

func inTx(ctx context.Context) (*db.Queries, error) {
	tx, err := database.MustTx(ctx)
	if err != nil {
		return nil, err
	}
	return db.New(tx), nil
}

func (*Runtime) Backlog(ctx context.Context) (domain.Backlog, string, error) {
	q, err := inTx(ctx)
	if err != nil {
		return domain.Backlog{}, "", err
	}
	row, err := q.ProcessingBacklog(ctx)
	if err != nil {
		return domain.Backlog{}, "", err
	}
	b := domain.Backlog{Batches: row.Batches, RollupSeconds: max(0, row.RollupSeconds), Backfills: row.Backfills, BackfillSeconds: max(0, row.BackfillSeconds)}
	if row.Timescale {
		b.FailedCompression, err = q.FailedCompressionJobs(ctx)
	}
	return b, row.PrimaryLsn, err
}

func (*Runtime) ReplicaLag(ctx context.Context, lsn string) (int64, error) {
	q, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	return q.ReplicaLagSeconds(ctx, lsn)
}
