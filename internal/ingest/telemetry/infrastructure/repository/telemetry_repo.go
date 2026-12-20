package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// CopyErrorEvents 在单事务内以 pgx CopyFrom 批量写入错误样本，消除批刷循环内逐行 INSERT 的 N+1 往返。
func (r *TelemetryRepo) CopyErrorEvents(ctx context.Context, items []teledomain.ErrorEventBatchItem) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	rows := make([][]any, 0, len(items))
	for _, it := range items {
		rec := it.Record
		meta := []byte("{}")
		if len(rec.Metadata) > 0 {
			meta = []byte(rec.Metadata)
		}
		rows = append(rows, []any{
			rec.ID,
			it.IssueID,
			rec.WebsiteID,
			rec.SessionID,
			rec.URLPath,
			rec.Name,
			rec.Message,
			rec.RawStack,
			rec.Release,
			rec.Environment,
			rec.Browser,
			rec.OS,
			rec.Device,
			meta,
			rec.OccurredAt.UTC(),
		})
	}
	cols := []string{
		"id", "issue_id", "website_id", "session_id", "url_path",
		"name", "message", "raw_stack", "release", "environment",
		"browser", "os", "device", "metadata", "occurred_at",
	}
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"ingest_error_events"}, cols, pgx.CopyFromRows(rows))
	if err != nil {
		return 0, fmt.Errorf("copy ingest_error_events: %w", err)
	}
	return n, nil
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

// PurgeWebsiteTelemetry 在事务内清空指定站点的错误样本与问题聚类记录。
func (r *TelemetryRepo) PurgeWebsiteTelemetry(ctx context.Context, websiteID uuid.UUID) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	q := db.New(tx)
	evRows, err := q.DeleteErrorEventsBySite(ctx, websiteID)
	if err != nil {
		return 0, fmt.Errorf("delete error events by site: %w", err)
	}
	issueRows, err := q.DeleteErrorIssuesBySite(ctx, websiteID)
	if err != nil {
		return 0, fmt.Errorf("delete error issues by site: %w", err)
	}
	return evRows + issueRows, nil
}

// PurgeExpiredTelemetry 在事务内清理早于 cutoff 的错误事件及未再活跃的错误问题；超表模式下优先整块回收过期分片。
func (r *TelemetryRepo) PurgeExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	q := db.New(tx)
	utcCutoff := cutoff.UTC()
	if _, dropErr := database.DropHypertableChunks(ctx, tx, "ingest_error_events", utcCutoff); dropErr != nil {
		return 0, fmt.Errorf("drop expired error event chunks: %w", dropErr)
	}
	evRows, err := q.DeleteExpiredErrorEvents(ctx, utcCutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired error events: %w", err)
	}
	issueRows, err := q.DeleteExpiredErrorIssues(ctx, utcCutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired error issues: %w", err)
	}
	return evRows + issueRows, nil
}

// CountExpiredTelemetry 在只读事务内预估早于 cutoff 的待清理错误事件行数。
func (r *TelemetryRepo) CountExpiredTelemetry(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n, err := db.New(tx).CountExpiredErrorEvents(ctx, cutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("count expired error events: %w", err)
	}
	return n, nil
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
