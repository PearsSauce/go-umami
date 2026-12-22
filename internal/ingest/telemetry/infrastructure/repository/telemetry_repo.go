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
	"umami-go/shared/common/idgen"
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

type issueKey struct {
	websiteID   uuid.UUID
	fingerprint string
}

func (r *TelemetryRepo) RecordErrorBatch(ctx context.Context, records []teledomain.ErrorRecord) (int64, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return 0, err
	}
	n := len(records)
	if n == 0 {
		return 0, nil
	}

	q := db.New(tx)
	keys := make(map[issueKey]uuid.UUID, n)
	var issues db.EnsureErrorIssuesParams
	for _, rec := range records {
		k := issueKey{rec.WebsiteID, rec.Fingerprint}
		if _, ok := keys[k]; ok {
			continue
		}
		keys[k] = uuid.Nil
		issues.Ids = append(issues.Ids, idgen.MustNewV7())
		issues.WebsiteIds = append(issues.WebsiteIds, rec.WebsiteID)
		issues.Fingerprints = append(issues.Fingerprints, rec.Fingerprint)
		issues.Names = append(issues.Names, rec.Name)
		issues.Messages = append(issues.Messages, rec.Message)
		issues.Stacks = append(issues.Stacks, rec.NormalizedStack)
		issues.SeenAt = append(issues.SeenAt, rec.OccurredAt.UTC())
	}
	created, err := q.EnsureErrorIssues(ctx, issues)
	if err != nil {
		return 0, fmt.Errorf("ensure error issues: %w", err)
	}
	locked, err := q.LockErrorIssues(ctx, db.LockErrorIssuesParams{WebsiteIds: issues.WebsiteIds, Fingerprints: issues.Fingerprints})
	if err != nil {
		return 0, fmt.Errorf("lock error issues: %w", err)
	}
	// 两条语句间若问题被清理，整批交回队列重试，避免静默遗漏样本。
	if len(locked) != len(keys) {
		return 0, teledomain.ErrIssueNotFound
	}
	for _, row := range locked {
		keys[issueKey{row.WebsiteID, row.Fingerprint}] = row.ID
	}

	events := db.RecordErrorEventsParams{
		Ids: make([]uuid.UUID, n), IssueIds: make([]uuid.UUID, n), WebsiteIds: make([]uuid.UUID, n), SessionIds: make([]uuid.UUID, n),
		Paths: make([]string, n), Names: make([]string, n), Messages: make([]string, n), Stacks: make([]string, n),
		Releases: make([]string, n), Environments: make([]string, n), Browsers: make([]string, n), Systems: make([]string, n),
		Devices: make([]string, n), Metadata: make([]string, n), OccurredAt: make([]time.Time, n), CreatedIds: created,
	}
	for i, rec := range records {
		events.Ids[i], events.WebsiteIds[i], events.SessionIds[i] = rec.ID, rec.WebsiteID, rec.SessionID
		events.IssueIds[i] = keys[issueKey{rec.WebsiteID, rec.Fingerprint}]
		events.Paths[i], events.Names[i], events.Messages[i] = rec.URLPath, rec.Name, rec.Message
		events.Stacks[i], events.Releases[i], events.Environments[i] = rec.RawStack, rec.Release, rec.Environment
		events.Browsers[i], events.Systems[i], events.Devices[i] = rec.Browser, rec.OS, rec.Device
		events.OccurredAt[i] = rec.OccurredAt.UTC()
		events.Metadata[i] = string(rec.Metadata)
		if len(rec.Metadata) == 0 {
			events.Metadata[i] = "{}"
		}
	}
	return q.RecordErrorEvents(ctx, events)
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
