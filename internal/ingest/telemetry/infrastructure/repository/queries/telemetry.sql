-- name: EnsureErrorIssues :many
-- 新问题先占用唯一键以满足明细外键约束，首次计数在同一事务按实际新增样本覆盖。
INSERT INTO ingest_error_issues (
    id, website_id, fingerprint, name, message, normalized_stack, first_seen_at, last_seen_at
)
SELECT UNNEST(sqlc.arg(ids)::uuid[]), UNNEST(sqlc.arg(website_ids)::uuid[]),
       UNNEST(sqlc.arg(fingerprints)::text[]), UNNEST(sqlc.arg(names)::text[]),
       UNNEST(sqlc.arg(messages)::text[]), UNNEST(sqlc.arg(stacks)::text[]),
       UNNEST(sqlc.arg(seen_at)::timestamptz[]), UNNEST(sqlc.arg(seen_at)::timestamptz[])
ORDER BY 2, 3
ON CONFLICT (website_id, fingerprint) DO NOTHING
RETURNING id;

-- name: LockErrorIssues :many
-- 冲突插入可能等待另一事务提交，必须在新语句快照内读取所属问题，按固定顺序加锁。
SELECT i.id, i.website_id, i.fingerprint
FROM ingest_error_issues i
JOIN (
    SELECT UNNEST(sqlc.arg(website_ids)::uuid[]) AS website_id,
           UNNEST(sqlc.arg(fingerprints)::text[]) AS fingerprint
) src ON i.website_id = src.website_id AND i.fingerprint = src.fingerprint
ORDER BY i.website_id, i.fingerprint
FOR NO KEY UPDATE OF i;

-- name: RecordErrorEvents :one
-- 已解决的问题只在收到新样本时重新打开。重放不能改写状态、次数与最近一次发生的上下文。
WITH fresh AS (
    INSERT INTO ingest_error_events (
        id, issue_id, website_id, session_id, url_path, name, message,
        raw_stack, release, environment, browser, os, device, metadata, occurred_at
    )
    SELECT UNNEST(sqlc.arg(ids)::uuid[]), UNNEST(sqlc.arg(issue_ids)::uuid[]),
           UNNEST(sqlc.arg(website_ids)::uuid[]), UNNEST(sqlc.arg(session_ids)::uuid[]),
           UNNEST(sqlc.arg(paths)::text[]), UNNEST(sqlc.arg(names)::text[]),
           UNNEST(sqlc.arg(messages)::text[]), UNNEST(sqlc.arg(stacks)::text[]),
           UNNEST(sqlc.arg(releases)::text[]), UNNEST(sqlc.arg(environments)::text[]),
           UNNEST(sqlc.arg(browsers)::text[]), UNNEST(sqlc.arg(systems)::text[]),
           UNNEST(sqlc.arg(devices)::text[]), UNNEST(sqlc.arg(metadata)::text[])::jsonb,
           UNNEST(sqlc.arg(occurred_at)::timestamptz[])
    ORDER BY 3, 15, 1
    ON CONFLICT (website_id, occurred_at, id) DO NOTHING
    RETURNING issue_id, id, occurred_at, url_path, release
), changes AS (
    SELECT issue_id, COUNT(*) AS delta, MIN(occurred_at) AS first_seen, MAX(occurred_at) AS last_seen,
           (ARRAY_AGG(url_path ORDER BY occurred_at DESC, id DESC))[1] AS last_path,
           (ARRAY_AGG(release ORDER BY occurred_at DESC, id DESC) FILTER (WHERE release <> ''))[1] AS last_release
    FROM fresh
    GROUP BY issue_id
), counted AS (
    UPDATE ingest_error_issues i SET
        occurrences = CASE WHEN i.id = ANY(sqlc.arg(created_ids)::uuid[]) THEN c.delta ELSE i.occurrences + c.delta END,
        first_seen_at = LEAST(i.first_seen_at, c.first_seen),
        last_seen_at = GREATEST(i.last_seen_at, c.last_seen),
        last_url_path = CASE WHEN c.last_seen >= i.last_seen_at THEN c.last_path ELSE i.last_url_path END,
        last_release = CASE WHEN c.last_seen >= i.last_seen_at THEN COALESCE(c.last_release, i.last_release) ELSE i.last_release END,
        status = CASE WHEN i.status = 'resolved' THEN 'open' ELSE i.status END
    FROM changes c WHERE i.id = c.issue_id
    RETURNING i.id
)
SELECT COUNT(*)::bigint AS inserted FROM fresh;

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
