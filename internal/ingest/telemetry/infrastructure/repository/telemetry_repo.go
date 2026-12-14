package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	teledomain "umami-go/internal/ingest/telemetry/domain"
	"umami-go/internal/ingest/telemetry/infrastructure/repository/db"
	"umami-go/shared/infrastructure/database"
)

// TelemetryRepo 实现 ingest.telemetry 持久化契约；所有方法首行调用 inTx(ctx) 严守统一事务守卫。
type TelemetryRepo struct{}

func NewTelemetryRepo() *TelemetryRepo {
	return &TelemetryRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *TelemetryRepo) UpsertErrorIssue(ctx context.Context, in teledomain.UpsertIssueInput) (teledomain.ErrorIssue, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return teledomain.ErrorIssue{}, err
	}
	row, err := db.New(tx).UpsertErrorIssue(ctx, db.UpsertErrorIssueParams{
		ID:              in.ID,
		WebsiteID:       in.WebsiteID,
		Fingerprint:     in.Fingerprint,
		Name:            in.Name,
		Message:         in.Message,
		NormalizedStack: in.NormalizedStack,
		Occurrences:     in.Occurrences,
		FirstSeenAt:     in.FirstSeenAt.UTC(),
		LastSeenAt:      in.LastSeenAt.UTC(),
		LastUrlPath:     in.LastURLPath,
		LastRelease:     in.LastRelease,
	})
	if err != nil {
		return teledomain.ErrorIssue{}, err
	}
	return toDomainIssue(row), nil
}

func (r *TelemetryRepo) InsertErrorEvent(ctx context.Context, issueID uuid.UUID, rec teledomain.ErrorRecord) error {
	tx, err := inTx(ctx)
	if err != nil {
		return err
	}
	return db.New(tx).InsertErrorEvent(ctx, db.InsertErrorEventParams{
		ID:          rec.ID,
		IssueID:     issueID,
		WebsiteID:   rec.WebsiteID,
		SessionID:   rec.SessionID,
		UrlPath:     rec.URLPath,
		Name:        rec.Name,
		Message:     rec.Message,
		RawStack:    rec.RawStack,
		Release:     rec.Release,
		Environment: rec.Environment,
		Browser:     rec.Browser,
		Os:          rec.OS,
		Device:      rec.Device,
		Metadata:    rec.Metadata,
		OccurredAt:  rec.OccurredAt.UTC(),
	})
}

func (r *TelemetryRepo) UpdateErrorIssueStatus(ctx context.Context, websiteID, issueID uuid.UUID, status string) (teledomain.ErrorIssue, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return teledomain.ErrorIssue{}, err
	}
	row, err := db.New(tx).UpdateErrorIssueStatus(ctx, db.UpdateErrorIssueStatusParams{
		WebsiteID: websiteID,
		ID:        issueID,
		Status:    status,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teledomain.ErrorIssue{}, teledomain.ErrIssueNotFound
		}
		return teledomain.ErrorIssue{}, err
	}
	return toDomainIssue(row), nil
}

func toDomainIssue(row db.IngestErrorIssue) teledomain.ErrorIssue {
	return teledomain.ErrorIssue{
		ID:              row.ID,
		WebsiteID:       row.WebsiteID,
		Fingerprint:     row.Fingerprint,
		Name:            row.Name,
		Message:         row.Message,
		NormalizedStack: row.NormalizedStack,
		Status:          row.Status,
		Occurrences:     row.Occurrences,
		FirstSeenAt:     row.FirstSeenAt,
		LastSeenAt:      row.LastSeenAt,
		LastURLPath:     row.LastUrlPath,
		LastRelease:     row.LastRelease,
	}
}
