-- name: CreateTeam :exec
INSERT INTO iam_teams (
    id, name, access_code, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5
);

-- name: GetTeamByID :one
SELECT
    id, name, access_code, created_at, updated_at
FROM iam_teams
WHERE id = $1;

-- name: GetTeamByAccessCode :one
SELECT
    id, name, access_code, created_at, updated_at
FROM iam_teams
WHERE access_code = $1;

-- name: UpdateTeamAccessCode :one
UPDATE iam_teams
SET access_code = $2,
    updated_at = $3
WHERE id = $1
RETURNING id, name, access_code, created_at, updated_at;

-- name: DeleteTeam :exec
DELETE FROM iam_teams
WHERE id = $1;

-- name: AddTeamMember :exec
INSERT INTO iam_team_members (
    id, team_id, user_id, role, created_at
) VALUES (
    $1, $2, $3, $4, $5
);

-- name: GetTeamMember :one
SELECT
    id, team_id, user_id, role, created_at
FROM iam_team_members
WHERE team_id = $1 AND user_id = $2;

-- name: ListTeamMembers :many
SELECT
    id, team_id, user_id, role, created_at
FROM iam_team_members
WHERE team_id = $1
ORDER BY created_at ASC;

-- name: ListTeamsByUser :many
SELECT
    t.id,
    t.name,
    t.access_code,
    t.created_at,
    m.role
FROM iam_teams t
JOIN iam_team_members m ON m.team_id = t.id
WHERE m.user_id = $1
ORDER BY t.created_at DESC;

-- name: UpdateTeamMemberRole :one
UPDATE iam_team_members
SET role = $3
WHERE team_id = $1 AND user_id = $2
RETURNING id, team_id, user_id, role, created_at;

-- name: RemoveTeamMember :execrows
DELETE FROM iam_team_members
WHERE team_id = $1 AND user_id = $2;

-- name: CountTeamOwners :one
SELECT COUNT(*)::bigint
FROM iam_team_members
WHERE team_id = $1 AND role = 'team-owner';

-- name: ListAllTeams :many
SELECT
    id, name, access_code, created_at, updated_at
FROM iam_teams
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountAllTeams :one
SELECT COUNT(*)::bigint
FROM iam_teams;

-- name: ListTeamsByIDs :many
SELECT
    id, name, access_code, created_at, updated_at
FROM iam_teams
WHERE id = ANY($1::uuid[]);

-- name: ListMembersByTeamIDs :many
SELECT
    id, team_id, user_id, role, created_at
FROM iam_team_members
WHERE team_id = ANY($1::uuid[])
ORDER BY created_at ASC;
