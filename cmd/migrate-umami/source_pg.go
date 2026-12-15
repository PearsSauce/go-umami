package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgSourceReader struct {
	pool      *pgxpool.Pool
	ownedPool bool
	schema    SourceSchema
}

func openPGSourceReader(ctx context.Context, dsn string) (*pgSourceReader, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect postgres source: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres source: %w", err)
	}
	r, err := newPGSourceReaderFromPool(ctx, pool, true)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return r, nil
}

func newPGSourceReaderFromPool(ctx context.Context, pool *pgxpool.Pool, owned bool) (*pgSourceReader, error) {
	schema, err := probePGSchema(ctx, pool)
	if err != nil {
		return nil, err
	}
	if !schema.HasTable("user") || !schema.HasTable("website") || !schema.HasTable("website_event") {
		return nil, fmt.Errorf("source postgres schema missing core Umami tables (user/website/website_event)")
	}
	return &pgSourceReader{pool: pool, ownedPool: owned, schema: schema}, nil
}

func (r *pgSourceReader) Close() {
	if r.ownedPool && r.pool != nil {
		r.pool.Close()
	}
}

func (r *pgSourceReader) Schema() SourceSchema {
	return r.schema
}

func probePGSchema(ctx context.Context, pool *pgxpool.Pool) (SourceSchema, error) {
	schema := newSourceSchema(DialectPostgres)
	rows, err := pool.Query(ctx, `
		SELECT LOWER(table_name), LOWER(column_name)
		FROM information_schema.columns
		WHERE table_schema = current_schema()
	`)
	if err != nil {
		return schema, fmt.Errorf("probe postgres source schema: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var tbl, col string
		if err := rows.Scan(&tbl, &col); err != nil {
			return schema, fmt.Errorf("scan postgres schema column: %w", err)
		}
		schema.Tables[tbl] = true
		if schema.Columns[tbl] == nil {
			schema.Columns[tbl] = make(map[string]bool)
		}
		schema.Columns[tbl][col] = true
	}
	if err := rows.Err(); err != nil {
		return schema, err
	}
	return schema, nil
}

func (r *pgSourceReader) CountAll(ctx context.Context, filter EventFilter) (SourceCounts, error) {
	var c SourceCounts
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM "user"`).Scan(&c.Users); err != nil {
		return c, fmt.Errorf("count source users: %w", err)
	}
	if r.schema.HasTable("team") {
		q := `SELECT COUNT(*)::bigint FROM team`
		if r.schema.HasColumn("team", "deleted_at") {
			q += ` WHERE deleted_at IS NULL`
		}
		if err := r.pool.QueryRow(ctx, q).Scan(&c.Teams); err != nil {
			return c, fmt.Errorf("count source teams: %w", err)
		}
	}
	if r.schema.HasTable("team_user") {
		if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM team_user`).Scan(&c.TeamMembers); err != nil {
			return c, fmt.Errorf("count source team_user: %w", err)
		}
	}

	if len(filter.WebsiteIDs) > 0 {
		if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM website WHERE website_id = ANY($1::uuid[])`, filter.WebsiteIDs).Scan(&c.Websites); err != nil {
			return c, fmt.Errorf("count filtered source websites: %w", err)
		}
	} else {
		if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM website`).Scan(&c.Websites); err != nil {
			return c, fmt.Errorf("count source websites: %w", err)
		}
	}

	whereSQL, args := buildPGEventFilterWhere(filter, 1, "website_event")
	evQ := `SELECT COUNT(*)::bigint FROM website_event`
	if whereSQL != "" {
		evQ += ` WHERE ` + whereSQL
	}
	if err := r.pool.QueryRow(ctx, evQ, args...).Scan(&c.Events); err != nil {
		return c, fmt.Errorf("count source website_event: %w", err)
	}

	if r.schema.HasTable("link") {
		q := `SELECT COUNT(*)::bigint FROM link`
		if r.schema.HasColumn("link", "deleted_at") {
			q += ` WHERE deleted_at IS NULL`
		}
		if err := r.pool.QueryRow(ctx, q).Scan(&c.Links); err != nil {
			return c, fmt.Errorf("count source links: %w", err)
		}
	}
	if r.schema.HasTable("pixel") {
		q := `SELECT COUNT(*)::bigint FROM pixel`
		if r.schema.HasColumn("pixel", "deleted_at") {
			q += ` WHERE deleted_at IS NULL`
		}
		if err := r.pool.QueryRow(ctx, q).Scan(&c.Pixels); err != nil {
			return c, fmt.Errorf("count source pixels: %w", err)
		}
	}
	if r.schema.HasTable("segment") {
		if len(filter.WebsiteIDs) > 0 {
			if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM segment WHERE website_id = ANY($1::uuid[])`, filter.WebsiteIDs).Scan(&c.Segments); err != nil {
				return c, fmt.Errorf("count source segments: %w", err)
			}
		} else {
			if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM segment`).Scan(&c.Segments); err != nil {
				return c, fmt.Errorf("count source segments: %w", err)
			}
		}
	}
	if r.schema.HasTable("board") {
		if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM board`).Scan(&c.Boards); err != nil {
			return c, fmt.Errorf("count source boards: %w", err)
		}
	}
	return c, nil
}

func (r *pgSourceReader) ListUsers(ctx context.Context) ([]SourceUser, error) {
	dispExpr := `''::text`
	if r.schema.HasColumn("user", "display_name") {
		dispExpr = `COALESCE(display_name, '')`
	}
	delExpr := `NULL::timestamptz`
	if r.schema.HasColumn("user", "deleted_at") {
		delExpr = `deleted_at`
	}
	updExpr := `created_at`
	if r.schema.HasColumn("user", "updated_at") {
		updExpr = `updated_at`
	}
	q := fmt.Sprintf(`
		SELECT user_id, username, %s, COALESCE(password, ''), COALESCE(role, 'user'), created_at, %s, %s
		FROM "user"
		ORDER BY created_at ASC, user_id ASC
	`, dispExpr, updExpr, delExpr)

	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source users: %w", err)
	}
	defer rows.Close()

	var out []SourceUser
	for rows.Next() {
		var u SourceUser
		var createdAt, updatedAt, deletedAt pgtype.Timestamptz
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.RawPassword, &u.Role, &createdAt, &updatedAt, &deletedAt); err != nil {
			return nil, fmt.Errorf("scan postgres source user: %w", err)
		}
		u.Disabled = deletedAt.Valid
		u.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		u.UpdatedAt = nonZeroTime(updatedAt, u.CreatedAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ListTeams(ctx context.Context) ([]SourceTeam, error) {
	if !r.schema.HasTable("team") {
		return nil, nil
	}
	where := ""
	if r.schema.HasColumn("team", "deleted_at") {
		where = "WHERE deleted_at IS NULL"
	}
	updExpr := "created_at"
	if r.schema.HasColumn("team", "updated_at") {
		updExpr = "updated_at"
	}
	q := fmt.Sprintf(`
		SELECT team_id, name, COALESCE(access_code, ''), created_at, %s
		FROM team
		%s
		ORDER BY created_at ASC, team_id ASC
	`, updExpr, where)

	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source teams: %w", err)
	}
	defer rows.Close()

	var out []SourceTeam
	for rows.Next() {
		var t SourceTeam
		var createdAt, updatedAt pgtype.Timestamptz
		if err := rows.Scan(&t.ID, &t.Name, &t.AccessCode, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan postgres source team: %w", err)
		}
		t.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		t.UpdatedAt = nonZeroTime(updatedAt, t.CreatedAt)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ListTeamMembers(ctx context.Context) ([]SourceTeamMember, error) {
	if !r.schema.HasTable("team_user") {
		return nil, nil
	}
	idCol := "team_user_id"
	if r.schema.HasColumn("team_user", "id") {
		idCol = "id"
	}
	q := fmt.Sprintf(`
		SELECT %s, team_id, user_id, COALESCE(role, 'team-member'), created_at
		FROM team_user
		ORDER BY created_at ASC, %s ASC
	`, idCol, idCol)
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source team_user: %w", err)
	}
	defer rows.Close()

	var out []SourceTeamMember
	for rows.Next() {
		var m SourceTeamMember
		var createdAt pgtype.Timestamptz
		if err := rows.Scan(&m.ID, &m.TeamID, &m.UserID, &m.Role, &createdAt); err != nil {
			return nil, fmt.Errorf("scan postgres source team_user: %w", err)
		}
		m.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ListWebsites(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceWebsite, error) {
	shareExpr := `''::text`
	if r.schema.HasColumn("website", "share_id") {
		shareExpr = `COALESCE(share_id, '')`
	}
	teamExpr := `NULL::uuid`
	if r.schema.HasColumn("website", "team_id") {
		teamExpr = `team_id`
	}
	resetExpr := `NULL::timestamptz`
	if r.schema.HasColumn("website", "reset_at") {
		resetExpr = `reset_at`
	}
	delExpr := `NULL::timestamptz`
	if r.schema.HasColumn("website", "deleted_at") {
		delExpr = `deleted_at`
	}
	updExpr := `created_at`
	if r.schema.HasColumn("website", "updated_at") {
		updExpr = `updated_at`
	}
	where := ""
	var args []any
	if len(websiteIDs) > 0 {
		where = "WHERE website_id = ANY($1::uuid[])"
		args = append(args, websiteIDs)
	}

	q := fmt.Sprintf(`
		SELECT website_id, name, COALESCE(domain, ''), %s, %s, user_id, %s, created_at, %s, %s
		FROM website
		%s
		ORDER BY created_at ASC, website_id ASC
	`, shareExpr, resetExpr, teamExpr, updExpr, delExpr, where)

	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read postgres source websites: %w", err)
	}
	defer rows.Close()

	var out []SourceWebsite
	for rows.Next() {
		var s SourceWebsite
		var rawUID, rawTID pgtype.UUID
		var resetAt, createdAt, updatedAt, deletedAt pgtype.Timestamptz
		if err := rows.Scan(
			&s.ID, &s.Name, &s.Domain, &s.ShareID, &resetAt,
			&rawUID, &rawTID, &createdAt, &updatedAt, &deletedAt,
		); err != nil {
			return nil, fmt.Errorf("scan postgres source website: %w", err)
		}
		if rawUID.Valid {
			u := uuid.UUID(rawUID.Bytes)
			s.UserID = &u
		}
		if rawTID.Valid {
			t := uuid.UUID(rawTID.Bytes)
			s.TeamID = &t
		}
		if resetAt.Valid {
			t := resetAt.Time.UTC()
			s.ResetAt = &t
		}
		if deletedAt.Valid {
			t := deletedAt.Time.UTC()
			s.DeletedAt = &t
		}
		s.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		s.UpdatedAt = nonZeroTime(updatedAt, s.CreatedAt)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Umami v3.5+ 将站点公开分享短码从 website.share_id 迁移至独立 share 表（share_type = 1）。
	if r.schema.HasTable("share") && r.schema.HasColumn("share", "entity_id") && r.schema.HasColumn("share", "slug") {
		shares, err := r.loadPGWebsiteShares(ctx)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].ShareID == "" {
				if slug, ok := shares[out[i].ID]; ok {
					out[i].ShareID = slug
				}
			}
		}
	}
	return out, nil
}

func (r *pgSourceReader) loadPGWebsiteShares(ctx context.Context) (map[uuid.UUID]string, error) {
	where := ""
	if r.schema.HasColumn("share", "share_type") {
		where = "WHERE share_type = 1"
	}
	q := fmt.Sprintf(`SELECT entity_id, COALESCE(slug, '') FROM share %s ORDER BY created_at ASC`, where)
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source share: %w", err)
	}
	defer rows.Close()

	res := make(map[uuid.UUID]string)
	for rows.Next() {
		var entityID uuid.UUID
		var slug string
		if err := rows.Scan(&entityID, &slug); err != nil {
			return nil, fmt.Errorf("scan postgres source share: %w", err)
		}
		slug = strings.TrimSpace(slug)
		if slug != "" {
			if _, exists := res[entityID]; !exists {
				res[entityID] = slug
			}
		}
	}
	return res, rows.Err()
}

func (r *pgSourceReader) ListLinks(ctx context.Context) ([]SourceLink, error) {
	var out []SourceLink
	if r.schema.HasTable("link") {
		items, err := r.listPGLinksOrPixels(ctx, "link", "link_id", "link")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	if r.schema.HasTable("pixel") {
		items, err := r.listPGLinksOrPixels(ctx, "pixel", "pixel_id", "pixel")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (r *pgSourceReader) listPGLinksOrPixels(ctx context.Context, table, idCol, kind string) ([]SourceLink, error) {
	if !r.schema.HasColumn(table, idCol) && r.schema.HasColumn(table, "id") {
		idCol = "id"
	}
	siteExpr := `NULL::uuid`
	if r.schema.HasColumn(table, "website_id") {
		siteExpr = `website_id`
	}
	userExpr := `NULL::uuid`
	if r.schema.HasColumn(table, "user_id") {
		userExpr = `user_id`
	}
	urlExpr := `''::text`
	if kind == "link" && r.schema.HasColumn(table, "url") {
		urlExpr = `COALESCE(url, '')`
	}
	updExpr := `created_at`
	if r.schema.HasColumn(table, "updated_at") {
		updExpr = `updated_at`
	}
	where := ""
	if r.schema.HasColumn(table, "deleted_at") {
		where = `WHERE deleted_at IS NULL`
	}
	q := fmt.Sprintf(`
		SELECT %s, %s, %s, COALESCE(name, ''), COALESCE(slug, ''), %s, created_at, %s
		FROM %s
		%s
		ORDER BY created_at ASC, %s ASC
	`, idCol, siteExpr, userExpr, urlExpr, updExpr, table, where, idCol)

	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source %s: %w", table, err)
	}
	defer rows.Close()

	var out []SourceLink
	for rows.Next() {
		var item SourceLink
		item.Kind = kind
		var rawSiteID, rawUserID pgtype.UUID
		var createdAt, updatedAt pgtype.Timestamptz
		if err := rows.Scan(&item.ID, &rawSiteID, &rawUserID, &item.Name, &item.Slug, &item.TargetURL, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan postgres source %s: %w", table, err)
		}
		if rawSiteID.Valid {
			id := uuid.UUID(rawSiteID.Bytes)
			item.WebsiteID = &id
		}
		if rawUserID.Valid {
			id := uuid.UUID(rawUserID.Bytes)
			item.UserID = &id
		}
		item.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		item.UpdatedAt = nonZeroTime(updatedAt, item.CreatedAt)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ListSegments(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceSegment, error) {
	if !r.schema.HasTable("segment") {
		return nil, nil
	}
	idCol := "segment_id"
	if !r.schema.HasColumn("segment", idCol) && r.schema.HasColumn("segment", "id") {
		idCol = "id"
	}
	paramExpr := `'{}'::text`
	switch {
	case r.schema.HasColumn("segment", "parameters"):
		paramExpr = `COALESCE(parameters::text, '{}')`
	case r.schema.HasColumn("segment", "value"):
		paramExpr = `COALESCE(value::text, '{}')`
	}
	updExpr := `created_at`
	if r.schema.HasColumn("segment", "updated_at") {
		updExpr = `updated_at`
	}
	where := ""
	var args []any
	if len(websiteIDs) > 0 {
		where = "WHERE website_id = ANY($1::uuid[])"
		args = append(args, websiteIDs)
	}
	q := fmt.Sprintf(`
		SELECT %s, website_id, COALESCE(type, 'segment'), COALESCE(name, ''), %s, created_at, %s
		FROM segment
		%s
		ORDER BY created_at ASC, %s ASC
	`, idCol, paramExpr, updExpr, where, idCol)

	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read postgres source segments: %w", err)
	}
	defer rows.Close()

	var out []SourceSegment
	for rows.Next() {
		var seg SourceSegment
		var rawParams string
		var createdAt, updatedAt pgtype.Timestamptz
		if err := rows.Scan(&seg.ID, &seg.WebsiteID, &seg.Kind, &seg.Name, &rawParams, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan postgres source segment: %w", err)
		}
		seg.Parameters = normalizeSegmentParametersJSON(rawParams)
		seg.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		seg.UpdatedAt = nonZeroTime(updatedAt, seg.CreatedAt)
		out = append(out, seg)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ListBoards(ctx context.Context) ([]SourceBoard, error) {
	if !r.schema.HasTable("board") {
		return nil, nil
	}
	idCol := "board_id"
	if !r.schema.HasColumn("board", idCol) && r.schema.HasColumn("board", "id") {
		idCol = "id"
	}
	siteExpr := `NULL::uuid`
	if r.schema.HasColumn("board", "website_id") {
		siteExpr = `website_id`
	}
	userExpr := `NULL::uuid`
	if r.schema.HasColumn("board", "user_id") {
		userExpr = `user_id`
	}
	descExpr := `''::text`
	if r.schema.HasColumn("board", "description") {
		descExpr = `COALESCE(description, '')`
	}
	paramExpr := `'[]'::text`
	switch {
	case r.schema.HasColumn("board", "parameters"):
		paramExpr = `COALESCE(parameters::text, '[]')`
	case r.schema.HasColumn("board", "options"):
		paramExpr = `COALESCE(options::text, '[]')`
	}
	updExpr := `created_at`
	if r.schema.HasColumn("board", "updated_at") {
		updExpr = `updated_at`
	}
	q := fmt.Sprintf(`
		SELECT %s, %s, %s, COALESCE(name, ''), %s, %s, created_at, %s
		FROM board
		ORDER BY created_at ASC, %s ASC
	`, idCol, siteExpr, userExpr, descExpr, paramExpr, updExpr, idCol)

	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read postgres source boards: %w", err)
	}
	defer rows.Close()

	var out []SourceBoard
	for rows.Next() {
		var b SourceBoard
		var rawSiteID, rawUserID pgtype.UUID
		var rawParams string
		var createdAt, updatedAt pgtype.Timestamptz
		if err := rows.Scan(&b.ID, &rawSiteID, &rawUserID, &b.Name, &b.Description, &rawParams, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan postgres source board: %w", err)
		}
		if rawSiteID.Valid {
			id := uuid.UUID(rawSiteID.Bytes)
			b.WebsiteID = &id
		}
		if rawUserID.Valid {
			id := uuid.UUID(rawUserID.Bytes)
			b.UserID = &id
		}
		b.Widgets = normalizeBoardWidgetsJSON(rawParams)
		b.CreatedAt = nonZeroTime(createdAt, time.Now().UTC())
		b.UpdatedAt = nonZeroTime(updatedAt, b.CreatedAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *pgSourceReader) ReadEventBatch(
	ctx context.Context,
	cursorTime time.Time,
	cursorID uuid.UUID,
	limit int,
	filter EventFilter,
) ([]SourceEvent, error) {
	visitExpr := `NULL::uuid`
	if r.schema.HasColumn("website_event", "visit_id") {
		visitExpr = `e.visit_id`
	}
	utmSrcExpr := `''::text`
	if r.schema.HasColumn("website_event", "utm_source") {
		utmSrcExpr = `COALESCE(e.utm_source, '')`
	}
	utmMedExpr := `''::text`
	if r.schema.HasColumn("website_event", "utm_medium") {
		utmMedExpr = `COALESCE(e.utm_medium, '')`
	}
	utmCampExpr := `''::text`
	if r.schema.HasColumn("website_event", "utm_campaign") {
		utmCampExpr = `COALESCE(e.utm_campaign, '')`
	}

	hostExpr := `''::text`
	hasEvHost := r.schema.HasColumn("website_event", "hostname")
	hasSessHost := r.schema.HasColumn("session", "hostname")
	switch {
	case hasEvHost && hasSessHost:
		hostExpr = `COALESCE(NULLIF(e.hostname, ''), s.hostname, '')`
	case hasEvHost:
		hostExpr = `COALESCE(e.hostname, '')`
	case hasSessHost:
		hostExpr = `COALESCE(s.hostname, '')`
	}

	regionExpr := `''::text`
	switch {
	case r.schema.HasColumn("session", "region"):
		regionExpr = `COALESCE(s.region, '')`
	case r.schema.HasColumn("session", "subdivision1"):
		regionExpr = `COALESCE(s.subdivision1, '')`
	}
	cityExpr := `''::text`
	if r.schema.HasColumn("session", "city") {
		cityExpr = `COALESCE(s.city, '')`
	}

	whereParts := []string{`(e.created_at, e.event_id) > ($1, $2)`}
	args := []any{cursorTime, cursorID}
	extraWhere, extraArgs := buildPGEventFilterWhere(filter, 3, "e")
	if extraWhere != "" {
		whereParts = append(whereParts, extraWhere)
		args = append(args, extraArgs...)
	}
	limitPos := len(args) + 1
	args = append(args, limit)

	q := fmt.Sprintf(`
		SELECT
			e.event_id,
			e.website_id,
			e.session_id,
			%s,
			e.created_at,
			COALESCE(e.url_path, '/'),
			COALESCE(e.url_query, ''),
			COALESCE(e.referrer_path, ''),
			COALESCE(e.referrer_query, ''),
			COALESCE(e.referrer_domain, ''),
			COALESCE(e.page_title, ''),
			COALESCE(e.event_type, 1),
			COALESCE(e.event_name, ''),
			%s,
			%s,
			%s,
			%s,
			COALESCE(s.browser, ''),
			COALESCE(s.os, ''),
			COALESCE(s.device, ''),
			COALESCE(s.screen, ''),
			COALESCE(s.language, ''),
			COALESCE(s.country, ''),
			%s,
			%s
		FROM website_event e
		LEFT JOIN session s ON s.session_id = e.session_id
		WHERE %s
		ORDER BY e.created_at ASC, e.event_id ASC
		LIMIT $%d
	`, visitExpr, utmSrcExpr, utmMedExpr, utmCampExpr, hostExpr, regionExpr, cityExpr, strings.Join(whereParts, " AND "), limitPos)

	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read postgres source website_event batch: %w", err)
	}

	batch := make([]SourceEvent, 0, limit)
	eventIDs := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var ev SourceEvent
		var rawVisitID pgtype.UUID
		if err := rows.Scan(
			&ev.EventID, &ev.WebsiteID, &ev.SessionID, &rawVisitID, &ev.CreatedAt,
			&ev.URLPath, &ev.URLQuery, &ev.ReferrerPath, &ev.ReferrerQuery, &ev.ReferrerDomain,
			&ev.PageTitle, &ev.EventType, &ev.EventName, &ev.UTMSource, &ev.UTMMedium, &ev.UTMCampaign,
			&ev.Hostname, &ev.Browser, &ev.OS, &ev.Device, &ev.Screen, &ev.Language, &ev.Country,
			&ev.Region, &ev.City,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan postgres source website_event: %w", err)
		}
		ev.CreatedAt = ev.CreatedAt.UTC()
		if rawVisitID.Valid {
			v := uuid.UUID(rawVisitID.Bytes)
			ev.VisitID = &v
		}
		batch = append(batch, ev)
		eventIDs = append(eventIDs, ev.EventID)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	if len(batch) > 0 && r.schema.HasTable("event_data") {
		propsMap, err := r.loadBatchEventProps(ctx, eventIDs)
		if err != nil {
			return nil, err
		}
		for i := range batch {
			if rawProps, ok := propsMap[batch[i].EventID]; ok {
				batch[i].Props = rawProps
			}
		}
	}
	return batch, nil
}

func (r *pgSourceReader) loadBatchEventProps(ctx context.Context, eventIDs []uuid.UUID) (map[uuid.UUID]json.RawMessage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT website_event_id, data_key, string_value, number_value, date_value, data_type
		FROM event_data
		WHERE website_event_id = ANY($1::uuid[])
	`, eventIDs)
	if err != nil {
		return nil, fmt.Errorf("read postgres source event_data: %w", err)
	}
	defer rows.Close()

	grouped := make(map[uuid.UUID]map[string]any)
	for rows.Next() {
		var (
			evID     uuid.UUID
			key      string
			strVal   pgtype.Text
			numVal   pgtype.Float8
			dateVal  pgtype.Timestamptz
			dataType int32
		)
		if err := rows.Scan(&evID, &key, &strVal, &numVal, &dateVal, &dataType); err != nil {
			return nil, fmt.Errorf("scan postgres source event_data: %w", err)
		}
		m, ok := grouped[evID]
		if !ok {
			m = make(map[string]any)
			grouped[evID] = m
		}
		switch {
		case dataType == 2 && numVal.Valid:
			m[key] = numVal.Float64
		case dataType == 4 && dateVal.Valid:
			m[key] = dateVal.Time.UTC().Format(time.RFC3339)
		case strVal.Valid:
			m[key] = strVal.String
		case numVal.Valid:
			m[key] = numVal.Float64
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return marshalEventPropsMap(grouped), nil
}

func (r *pgSourceReader) VerifyWebsiteCounts(ctx context.Context, filter EventFilter) (map[uuid.UUID]VerifyCountRow, error) {
	whereSQL, args := buildPGEventFilterWhere(filter, 1, "website_event")
	q := `
		SELECT
			website_id,
			COUNT(*)::bigint,
			COALESCE(SUM(CASE WHEN COALESCE(event_type, 1) <> 2 THEN 1 ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN COALESCE(event_type, 1) = 2 THEN 1 ELSE 0 END), 0)::bigint,
			COUNT(DISTINCT session_id)::bigint
		FROM website_event
	`
	if whereSQL != "" {
		q += ` WHERE ` + whereSQL
	}
	q += ` GROUP BY website_id`

	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("verify postgres source website counts: %w", err)
	}
	defer rows.Close()

	out := make(map[uuid.UUID]VerifyCountRow)
	for rows.Next() {
		var row VerifyCountRow
		if err := rows.Scan(&row.WebsiteID, &row.TotalEvents, &row.Pageviews, &row.CustomEvents, &row.DistinctSessions); err != nil {
			return nil, fmt.Errorf("scan postgres verify counts: %w", err)
		}
		out[row.WebsiteID] = row
	}
	return out, rows.Err()
}

func buildPGEventFilterWhere(filter EventFilter, startArg int, alias string) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	var parts []string
	var args []any
	pos := startArg
	if len(filter.WebsiteIDs) > 0 {
		parts = append(parts, fmt.Sprintf("%swebsite_id = ANY($%d::uuid[])", prefix, pos))
		args = append(args, filter.WebsiteIDs)
		pos++
	}
	if filter.Since != nil {
		parts = append(parts, fmt.Sprintf("%screated_at >= $%d", prefix, pos))
		args = append(args, filter.Since.UTC())
		pos++
	}
	if filter.Until != nil {
		parts = append(parts, fmt.Sprintf("%screated_at <= $%d", prefix, pos))
		args = append(args, filter.Until.UTC())
	}
	return strings.Join(parts, " AND "), args
}
