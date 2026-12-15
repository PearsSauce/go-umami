package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	expdomain "umami-go/internal/analytics/experience/domain"
	"umami-go/shared/infrastructure/database"
)

// ExperienceRepo 实现 analytics.experience 只读仓储；所有方法首行走 inTx(ctx)，严禁 import ingest 基础设施。
type ExperienceRepo struct{}

func NewExperienceRepo() *ExperienceRepo {
	return &ExperienceRepo{}
}

func inTx(ctx context.Context) (database.Transaction, error) {
	return database.MustTx(ctx)
}

func (r *ExperienceRepo) ListErrorIssues(
	ctx context.Context,
	websiteID uuid.UUID,
	status string,
	start, end time.Time,
	limit int32,
) ([]expdomain.ErrorIssueItem, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := tx.Query(ctx, `
		SELECT
			i.id,
			i.website_id,
			i.fingerprint,
			i.name,
			i.message,
			i.normalized_stack,
			i.status,
			i.occurrences,
			COALESCE(COUNT(DISTINCT e.session_id), 0)::bigint AS affected_sessions,
			i.first_seen_at,
			i.last_seen_at,
			i.last_url_path,
			i.last_release
		FROM ingest_error_issues i
		LEFT JOIN ingest_error_events e
			ON e.issue_id = i.id AND e.website_id = i.website_id
		WHERE i.website_id = $1
		  AND ($2 = '' OR i.status = $2)
		  AND i.last_seen_at >= $3
		  AND i.last_seen_at < $4
		GROUP BY i.id, i.website_id, i.fingerprint, i.name, i.message, i.normalized_stack,
		         i.status, i.occurrences, i.first_seen_at, i.last_seen_at, i.last_url_path, i.last_release
		ORDER BY i.last_seen_at DESC
		LIMIT $5
	`, websiteID, status, start.UTC(), end.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list error issues: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.ErrorIssueItem, 0)
	for rows.Next() {
		var item expdomain.ErrorIssueItem
		if err := rows.Scan(
			&item.ID, &item.WebsiteID, &item.Fingerprint, &item.Name,
			&item.Message, &item.NormalizedStack, &item.Status, &item.Occurrences,
			&item.AffectedSessions, &item.FirstSeenAt, &item.LastSeenAt,
			&item.LastURLPath, &item.LastRelease,
		); err != nil {
			return nil, fmt.Errorf("scan error issue: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) ListErrorEvents(
	ctx context.Context,
	websiteID, issueID uuid.UUID,
	limit int32,
) ([]expdomain.ErrorEventItem, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := tx.Query(ctx, `
		SELECT
			id, issue_id, website_id, session_id, url_path, name, message,
			raw_stack, release, environment, browser, os, device, metadata, occurred_at
		FROM ingest_error_events
		WHERE website_id = $1 AND issue_id = $2
		ORDER BY occurred_at DESC
		LIMIT $3
	`, websiteID, issueID, limit)
	if err != nil {
		return nil, fmt.Errorf("list error events: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.ErrorEventItem, 0)
	for rows.Next() {
		var item expdomain.ErrorEventItem
		var rawMeta []byte
		if err := rows.Scan(
			&item.ID, &item.IssueID, &item.WebsiteID, &item.SessionID,
			&item.URLPath, &item.Name, &item.Message, &item.RawStack,
			&item.Release, &item.Environment, &item.Browser, &item.OS,
			&item.Device, &rawMeta, &item.OccurredAt,
		); err != nil {
			return nil, fmt.Errorf("scan error event: %w", err)
		}
		if len(rawMeta) == 0 {
			item.Metadata = json.RawMessage(`{}`)
		} else {
			item.Metadata = json.RawMessage(rawMeta)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) GetVitalsSummary(
	ctx context.Context,
	websiteID uuid.UUID,
	urlPath string,
	start, end time.Time,
) ([]expdomain.VitalMetricSummary, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT
			metric_name,
			COUNT(*)::bigint AS samples,
			percentile_cont(0.50) WITHIN GROUP (ORDER BY metric_value)::double precision AS p50,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value)::double precision AS p75,
			percentile_cont(0.95) WITHIN GROUP (ORDER BY metric_value)::double precision AS p95,
			COUNT(*) FILTER (WHERE rating = 'good')::bigint AS good_count,
			COUNT(*) FILTER (WHERE rating = 'needs-improvement')::bigint AS needs_improvement_count,
			COUNT(*) FILTER (WHERE rating = 'poor')::bigint AS poor_count
		FROM ingest_web_vitals
		WHERE website_id = $1
		  AND ($2 = '' OR url_path = $2)
		  AND created_at >= $3
		  AND created_at < $4
		GROUP BY metric_name
		ORDER BY CASE metric_name
			WHEN 'LCP' THEN 1
			WHEN 'INP' THEN 2
			WHEN 'CLS' THEN 3
			WHEN 'FCP' THEN 4
			WHEN 'TTFB' THEN 5
			ELSE 9
		END
	`, websiteID, urlPath, start.UTC(), end.UTC())
	if err != nil {
		return nil, fmt.Errorf("get vitals summary: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.VitalMetricSummary, 0)
	for rows.Next() {
		var item expdomain.VitalMetricSummary
		if err := rows.Scan(
			&item.MetricName, &item.Samples, &item.P50, &item.P75, &item.P95,
			&item.GoodCount, &item.NeedsImprovementCount, &item.PoorCount,
		); err != nil {
			return nil, fmt.Errorf("scan vitals summary: %w", err)
		}
		item.P50 = roundVital(item.MetricName, item.P50)
		item.P75 = roundVital(item.MetricName, item.P75)
		item.P95 = roundVital(item.MetricName, item.P95)
		if item.Samples > 0 {
			item.GoodRate = math.Round((float64(item.GoodCount)/float64(item.Samples))*1000) / 10
		}
		item.P75Rating = expdomain.ClassifyVitalRating(item.MetricName, item.P75)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *ExperienceRepo) ListVitalsByPath(
	ctx context.Context,
	websiteID uuid.UUID,
	start, end time.Time,
	limit int32,
) ([]expdomain.VitalPathBreakdown, error) {
	tx, err := inTx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := tx.Query(ctx, `
		SELECT
			url_path,
			COUNT(*)::bigint AS samples,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value) FILTER (WHERE metric_name = 'LCP')::double precision AS lcp_p75,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value) FILTER (WHERE metric_name = 'INP')::double precision AS inp_p75,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value) FILTER (WHERE metric_name = 'CLS')::double precision AS cls_p75,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value) FILTER (WHERE metric_name = 'FCP')::double precision AS fcp_p75,
			percentile_cont(0.75) WITHIN GROUP (ORDER BY metric_value) FILTER (WHERE metric_name = 'TTFB')::double precision AS ttfb_p75,
			COUNT(*) FILTER (WHERE rating = 'poor')::bigint AS poor_count
		FROM ingest_web_vitals
		WHERE website_id = $1
		  AND created_at >= $2
		  AND created_at < $3
		GROUP BY url_path
		ORDER BY samples DESC, url_path ASC
		LIMIT $4
	`, websiteID, start.UTC(), end.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list vitals by path: %w", err)
	}
	defer rows.Close()

	out := make([]expdomain.VitalPathBreakdown, 0)
	for rows.Next() {
		var item expdomain.VitalPathBreakdown
		var poorCount int64
		if err := rows.Scan(
			&item.URLPath, &item.Samples,
			&item.LCPP75, &item.INPP75, &item.CLSP75, &item.FCPP75, &item.TTFBP75,
			&poorCount,
		); err != nil {
			return nil, fmt.Errorf("scan vitals by path: %w", err)
		}
		if item.LCPP75 != nil {
			v := roundVital("LCP", *item.LCPP75)
			item.LCPP75 = &v
		}
		if item.INPP75 != nil {
			v := roundVital("INP", *item.INPP75)
			item.INPP75 = &v
		}
		if item.CLSP75 != nil {
			v := roundVital("CLS", *item.CLSP75)
			item.CLSP75 = &v
		}
		if item.FCPP75 != nil {
			v := roundVital("FCP", *item.FCPP75)
			item.FCPP75 = &v
		}
		if item.TTFBP75 != nil {
			v := roundVital("TTFB", *item.TTFBP75)
			item.TTFBP75 = &v
		}
		if item.Samples > 0 {
			item.PoorRate = math.Round((float64(poorCount)/float64(item.Samples))*1000) / 10
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func roundVital(metric string, val float64) float64 {
	if metric == "CLS" {
		return math.Round(val*1000) / 1000
	}
	return math.Round(val*10) / 10
}
