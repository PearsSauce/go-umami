-- name: UpsertErrorIssue :one
INSERT INTO ingest_error_issues (
    id, website_id, fingerprint, name, message, normalized_stack,
    status, occurrences, first_seen_at, last_seen_at, last_url_path, last_release
) VALUES (
    $1, $2, $3, $4, $5, $6,
    'open', $7, $8, $9, $10, $11
)
ON CONFLICT (website_id, fingerprint) DO UPDATE SET
    occurrences = ingest_error_issues.occurrences + EXCLUDED.occurrences,
    last_seen_at = GREATEST(ingest_error_issues.last_seen_at, EXCLUDED.last_seen_at),
    last_url_path = EXCLUDED.last_url_path,
    last_release = CASE
        WHEN EXCLUDED.last_release <> '' THEN EXCLUDED.last_release
        ELSE ingest_error_issues.last_release
    END,
    status = CASE
        WHEN ingest_error_issues.status = 'resolved' THEN 'open'
        ELSE ingest_error_issues.status
    END
RETURNING id, website_id, fingerprint, name, message, normalized_stack, status, occurrences, first_seen_at, last_seen_at, last_url_path, last_release;

-- name: InsertErrorEvent :exec
INSERT INTO ingest_error_events (
    id, issue_id, website_id, session_id, url_path, name, message,
    raw_stack, release, environment, browser, os, device, metadata, occurred_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10, $11, $12, $13, $14, $15
);

-- name: UpdateErrorIssueStatus :one
UPDATE ingest_error_issues
SET status = $3
WHERE website_id = $1 AND id = $2
RETURNING id, website_id, fingerprint, name, message, normalized_stack, status, occurrences, first_seen_at, last_seen_at, last_url_path, last_release;

-- name: DeleteErrorEventsBySite :execrows
DELETE FROM ingest_error_events
WHERE website_id = $1;

-- name: DeleteErrorIssuesBySite :execrows
DELETE FROM ingest_error_issues
WHERE website_id = $1;

-- name: CountExpiredErrorEvents :one
SELECT COUNT(*)::bigint
FROM ingest_error_events
WHERE occurred_at < $1;

-- name: DeleteExpiredErrorEvents :execrows
DELETE FROM ingest_error_events
WHERE occurred_at < $1;

-- name: DeleteExpiredErrorIssues :execrows
DELETE FROM ingest_error_issues
WHERE last_seen_at < $1;
