package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

type mysqlSourceReader struct {
	db     *sql.DB
	schema SourceSchema
}

func openMySQLSourceReader(ctx context.Context, rawDSN string) (*mysqlSourceReader, error) {
	dsn, err := normalizeMySQLDSN(rawDSN)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql source: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping mysql source: %w", err)
	}
	schema, err := probeMySQLSchema(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if !schema.HasTable("user") || !schema.HasTable("website") || !schema.HasTable("website_event") {
		_ = db.Close()
		return nil, fmt.Errorf("source mysql schema missing core Umami tables (user/website/website_event)")
	}
	return &mysqlSourceReader{db: db, schema: schema}, nil
}

func (r *mysqlSourceReader) Close() {
	if r.db != nil {
		_ = r.db.Close()
	}
}

func (r *mysqlSourceReader) Schema() SourceSchema {
	return r.schema
}

func probeMySQLSchema(ctx context.Context, db *sql.DB) (SourceSchema, error) {
	schema := newSourceSchema(DialectMySQL)
	rows, err := db.QueryContext(ctx, `
		SELECT LOWER(table_name), LOWER(column_name)
		FROM information_schema.columns
		WHERE table_schema = DATABASE()
	`)
	if err != nil {
		return schema, fmt.Errorf("probe mysql source schema: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var tbl, col string
		if err := rows.Scan(&tbl, &col); err != nil {
			return schema, fmt.Errorf("scan mysql schema column: %w", err)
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

func (r *mysqlSourceReader) CountAll(ctx context.Context, filter EventFilter) (SourceCounts, error) {
	var c SourceCounts
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `user`").Scan(&c.Users); err != nil {
		return c, fmt.Errorf("count mysql source users: %w", err)
	}
	if r.schema.HasTable("team") {
		q := "SELECT COUNT(*) FROM `team`"
		if r.schema.HasColumn("team", "deleted_at") {
			q += " WHERE deleted_at IS NULL"
		}
		if err := r.db.QueryRowContext(ctx, q).Scan(&c.Teams); err != nil {
			return c, fmt.Errorf("count mysql source teams: %w", err)
		}
	}
	if r.schema.HasTable("team_user") {
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `team_user`").Scan(&c.TeamMembers); err != nil {
			return c, fmt.Errorf("count mysql source team_user: %w", err)
		}
	}

	if len(filter.WebsiteIDs) > 0 {
		inSQL, inArgs := buildMySQLUUIDIn(filter.WebsiteIDs)
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `website` WHERE website_id IN ("+inSQL+")", inArgs...).Scan(&c.Websites); err != nil {
			return c, fmt.Errorf("count mysql filtered websites: %w", err)
		}
	} else {
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `website`").Scan(&c.Websites); err != nil {
			return c, fmt.Errorf("count mysql source websites: %w", err)
		}
	}

	whereSQL, args := buildMySQLEventFilterWhere(filter, "")
	evQ := "SELECT COUNT(*) FROM `website_event`"
	if whereSQL != "" {
		evQ += " WHERE " + whereSQL
	}
	if err := r.db.QueryRowContext(ctx, evQ, args...).Scan(&c.Events); err != nil {
		return c, fmt.Errorf("count mysql source website_event: %w", err)
	}

	if r.schema.HasTable("link") {
		q := "SELECT COUNT(*) FROM `link`"
		if r.schema.HasColumn("link", "deleted_at") {
			q += " WHERE deleted_at IS NULL"
		}
		if err := r.db.QueryRowContext(ctx, q).Scan(&c.Links); err != nil {
			return c, fmt.Errorf("count mysql source links: %w", err)
		}
	}
	if r.schema.HasTable("pixel") {
		q := "SELECT COUNT(*) FROM `pixel`"
		if r.schema.HasColumn("pixel", "deleted_at") {
			q += " WHERE deleted_at IS NULL"
		}
		if err := r.db.QueryRowContext(ctx, q).Scan(&c.Pixels); err != nil {
			return c, fmt.Errorf("count mysql source pixels: %w", err)
		}
	}
	if r.schema.HasTable("segment") {
		if len(filter.WebsiteIDs) > 0 {
			inSQL, inArgs := buildMySQLUUIDIn(filter.WebsiteIDs)
			if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `segment` WHERE website_id IN ("+inSQL+")", inArgs...).Scan(&c.Segments); err != nil {
				return c, fmt.Errorf("count mysql source segments: %w", err)
			}
		} else {
			if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `segment`").Scan(&c.Segments); err != nil {
				return c, fmt.Errorf("count mysql source segments: %w", err)
			}
		}
	}
	if r.schema.HasTable("board") {
		if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM `board`").Scan(&c.Boards); err != nil {
			return c, fmt.Errorf("count mysql source boards: %w", err)
		}
	}
	return c, nil
}

func (r *mysqlSourceReader) ListUsers(ctx context.Context) ([]SourceUser, error) {
	dispExpr := "''"
	if r.schema.HasColumn("user", "display_name") {
		dispExpr = "COALESCE(display_name, '')"
	}
	delExpr := "NULL"
	if r.schema.HasColumn("user", "deleted_at") {
		delExpr = "deleted_at"
	}
	updExpr := "created_at"
	if r.schema.HasColumn("user", "updated_at") {
		updExpr = "updated_at"
	}
	q := fmt.Sprintf(
		"SELECT user_id, username, %s, COALESCE(password, ''), COALESCE(role, 'user'), created_at, %s, %s FROM `user` ORDER BY created_at ASC, user_id ASC",
		dispExpr, updExpr, delExpr,
	)

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source users: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceUser
	for rows.Next() {
		var (
			rawID                       string
			u                           SourceUser
			createdAt, updatedAt, delAt sql.NullTime
		)
		if err := rows.Scan(&rawID, &u.Username, &u.DisplayName, &u.RawPassword, &u.Role, &createdAt, &updatedAt, &delAt); err != nil {
			return nil, fmt.Errorf("scan mysql source user: %w", err)
		}
		parsedID, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql user_id %q: %w", rawID, err)
		}
		u.ID = parsedID
		u.Disabled = delAt.Valid
		u.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		u.UpdatedAt = nonZeroNullTime(updatedAt, u.CreatedAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ListTeams(ctx context.Context) ([]SourceTeam, error) {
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
	q := fmt.Sprintf(
		"SELECT team_id, name, COALESCE(access_code, ''), created_at, %s FROM `team` %s ORDER BY created_at ASC, team_id ASC",
		updExpr, where,
	)

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source teams: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceTeam
	for rows.Next() {
		var rawID string
		var t SourceTeam
		var createdAt, updatedAt sql.NullTime
		if err := rows.Scan(&rawID, &t.Name, &t.AccessCode, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan mysql source team: %w", err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql team_id %q: %w", rawID, err)
		}
		t.ID = id
		t.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		t.UpdatedAt = nonZeroNullTime(updatedAt, t.CreatedAt)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ListTeamMembers(ctx context.Context) ([]SourceTeamMember, error) {
	if !r.schema.HasTable("team_user") {
		return nil, nil
	}
	idCol := "team_user_id"
	if r.schema.HasColumn("team_user", "id") {
		idCol = "id"
	}
	q := fmt.Sprintf(
		"SELECT %s, team_id, user_id, COALESCE(role, 'team-member'), created_at FROM `team_user` ORDER BY created_at ASC, %s ASC",
		idCol, idCol,
	)
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source team_user: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceTeamMember
	for rows.Next() {
		var rawID, rawTID, rawUID string
		var m SourceTeamMember
		var createdAt sql.NullTime
		if err := rows.Scan(&rawID, &rawTID, &rawUID, &m.Role, &createdAt); err != nil {
			return nil, fmt.Errorf("scan mysql source team_user: %w", err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql team_user id %q: %w", rawID, err)
		}
		tid, err := uuid.Parse(strings.TrimSpace(rawTID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql team_user team_id %q: %w", rawTID, err)
		}
		uid, err := uuid.Parse(strings.TrimSpace(rawUID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql team_user user_id %q: %w", rawUID, err)
		}
		m.ID = id
		m.TeamID = tid
		m.UserID = uid
		m.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ListWebsites(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceWebsite, error) {
	shareExpr := "''"
	if r.schema.HasColumn("website", "share_id") {
		shareExpr = "COALESCE(share_id, '')"
	}
	teamExpr := "NULL"
	if r.schema.HasColumn("website", "team_id") {
		teamExpr = "team_id"
	}
	resetExpr := "NULL"
	if r.schema.HasColumn("website", "reset_at") {
		resetExpr = "reset_at"
	}
	delExpr := "NULL"
	if r.schema.HasColumn("website", "deleted_at") {
		delExpr = "deleted_at"
	}
	updExpr := "created_at"
	if r.schema.HasColumn("website", "updated_at") {
		updExpr = "updated_at"
	}
	where := ""
	var args []any
	if len(websiteIDs) > 0 {
		inSQL, inArgs := buildMySQLUUIDIn(websiteIDs)
		where = "WHERE website_id IN (" + inSQL + ")"
		args = append(args, inArgs...)
	}

	q := fmt.Sprintf(
		"SELECT website_id, name, COALESCE(domain, ''), %s, %s, user_id, %s, created_at, %s, %s FROM `website` %s ORDER BY created_at ASC, website_id ASC",
		shareExpr, resetExpr, teamExpr, updExpr, delExpr, where,
	)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read mysql source websites: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceWebsite
	for rows.Next() {
		var rawID string
		var rawUID, rawTID sql.NullString
		var resetAt, createdAt, updatedAt, delAt sql.NullTime
		var s SourceWebsite
		if err := rows.Scan(
			&rawID, &s.Name, &s.Domain, &s.ShareID, &resetAt,
			&rawUID, &rawTID, &createdAt, &updatedAt, &delAt,
		); err != nil {
			return nil, fmt.Errorf("scan mysql source website: %w", err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			return nil, fmt.Errorf("parse mysql website_id %q: %w", rawID, err)
		}
		s.ID = id
		if u := parseOptionalUUID(rawUID); u != nil {
			s.UserID = u
		}
		if t := parseOptionalUUID(rawTID); t != nil {
			s.TeamID = t
		}
		if resetAt.Valid {
			t := resetAt.Time.UTC()
			s.ResetAt = &t
		}
		if delAt.Valid {
			t := delAt.Time.UTC()
			s.DeletedAt = &t
		}
		s.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		s.UpdatedAt = nonZeroNullTime(updatedAt, s.CreatedAt)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Umami v3.5+ 将站点公开分享短码拆分至独立 share 表（share_type = 1）。
	if r.schema.HasTable("share") && r.schema.HasColumn("share", "entity_id") && r.schema.HasColumn("share", "slug") {
		shares, err := r.loadMySQLWebsiteShares(ctx)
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

func (r *mysqlSourceReader) loadMySQLWebsiteShares(ctx context.Context) (map[uuid.UUID]string, error) {
	where := ""
	if r.schema.HasColumn("share", "share_type") {
		where = "WHERE share_type = 1"
	}
	// #nosec G201 -- where 条件仅取自静态常量，无外部输入拼接。
	q := fmt.Sprintf("SELECT entity_id, COALESCE(slug, '') FROM `share` %s ORDER BY created_at ASC", where)
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source share: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := make(map[uuid.UUID]string)
	for rows.Next() {
		var rawID, slug string
		if err := rows.Scan(&rawID, &slug); err != nil {
			return nil, fmt.Errorf("scan mysql source share: %w", err)
		}
		entityID, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			continue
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

func (r *mysqlSourceReader) ListLinks(ctx context.Context) ([]SourceLink, error) {
	var out []SourceLink
	if r.schema.HasTable("link") {
		items, err := r.listMySQLLinksOrPixels(ctx, "link", "link_id", "link")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	if r.schema.HasTable("pixel") {
		items, err := r.listMySQLLinksOrPixels(ctx, "pixel", "pixel_id", "pixel")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (r *mysqlSourceReader) listMySQLLinksOrPixels(ctx context.Context, table, idCol, kind string) ([]SourceLink, error) {
	if !r.schema.HasColumn(table, idCol) && r.schema.HasColumn(table, "id") {
		idCol = "id"
	}
	siteExpr := "NULL"
	if r.schema.HasColumn(table, "website_id") {
		siteExpr = "website_id"
	}
	userExpr := "NULL"
	if r.schema.HasColumn(table, "user_id") {
		userExpr = "user_id"
	}
	urlExpr := "''"
	if kind == "link" && r.schema.HasColumn(table, "url") {
		urlExpr = "COALESCE(url, '')"
	}
	updExpr := "created_at"
	if r.schema.HasColumn(table, "updated_at") {
		updExpr = "updated_at"
	}
	where := ""
	if r.schema.HasColumn(table, "deleted_at") {
		where = "WHERE deleted_at IS NULL"
	}
	// #nosec G201 -- 表名与列名均来自内部固定白名单常量，不接受任何外部用户输入。
	q := fmt.Sprintf(
		"SELECT %s, %s, %s, COALESCE(name, ''), COALESCE(slug, ''), %s, created_at, %s FROM `%s` %s ORDER BY created_at ASC, %s ASC",
		idCol, siteExpr, userExpr, urlExpr, updExpr, table, where, idCol,
	)

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceLink
	for rows.Next() {
		var rawID string
		var rawSiteID, rawUserID sql.NullString
		var createdAt, updatedAt sql.NullTime
		var item SourceLink
		item.Kind = kind
		if err := rows.Scan(&rawID, &rawSiteID, &rawUserID, &item.Name, &item.Slug, &item.TargetURL, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan mysql source %s: %w", table, err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			continue
		}
		item.ID = id
		item.WebsiteID = parseOptionalUUID(rawSiteID)
		item.UserID = parseOptionalUUID(rawUserID)
		item.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		item.UpdatedAt = nonZeroNullTime(updatedAt, item.CreatedAt)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ListSegments(ctx context.Context, websiteIDs []uuid.UUID) ([]SourceSegment, error) {
	if !r.schema.HasTable("segment") {
		return nil, nil
	}
	idCol := "segment_id"
	if !r.schema.HasColumn("segment", idCol) && r.schema.HasColumn("segment", "id") {
		idCol = "id"
	}
	paramExpr := "'{}'"
	switch {
	case r.schema.HasColumn("segment", "parameters"):
		paramExpr = "COALESCE(CAST(parameters AS CHAR), '{}')"
	case r.schema.HasColumn("segment", "value"):
		paramExpr = "COALESCE(CAST(value AS CHAR), '{}')"
	}
	updExpr := "created_at"
	if r.schema.HasColumn("segment", "updated_at") {
		updExpr = "updated_at"
	}
	where := ""
	var args []any
	if len(websiteIDs) > 0 {
		inSQL, inArgs := buildMySQLUUIDIn(websiteIDs)
		where = "WHERE website_id IN (" + inSQL + ")"
		args = append(args, inArgs...)
	}
	q := fmt.Sprintf(
		"SELECT %s, website_id, COALESCE(type, 'segment'), COALESCE(name, ''), %s, created_at, %s FROM `segment` %s ORDER BY created_at ASC, %s ASC",
		idCol, paramExpr, updExpr, where, idCol,
	)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("read mysql source segments: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceSegment
	for rows.Next() {
		var rawID, rawSiteID, rawParams string
		var seg SourceSegment
		var createdAt, updatedAt sql.NullTime
		if err := rows.Scan(&rawID, &rawSiteID, &seg.Kind, &seg.Name, &rawParams, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan mysql source segment: %w", err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			continue
		}
		siteID, err := uuid.Parse(strings.TrimSpace(rawSiteID))
		if err != nil {
			continue
		}
		seg.ID = id
		seg.WebsiteID = siteID
		seg.Parameters = normalizeSegmentParametersJSON(rawParams)
		seg.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		seg.UpdatedAt = nonZeroNullTime(updatedAt, seg.CreatedAt)
		out = append(out, seg)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ListBoards(ctx context.Context) ([]SourceBoard, error) {
	if !r.schema.HasTable("board") {
		return nil, nil
	}
	idCol := "board_id"
	if !r.schema.HasColumn("board", idCol) && r.schema.HasColumn("board", "id") {
		idCol = "id"
	}
	siteExpr := "NULL"
	if r.schema.HasColumn("board", "website_id") {
		siteExpr = "website_id"
	}
	userExpr := "NULL"
	if r.schema.HasColumn("board", "user_id") {
		userExpr = "user_id"
	}
	descExpr := "''"
	if r.schema.HasColumn("board", "description") {
		descExpr = "COALESCE(description, '')"
	}
	paramExpr := "'[]'"
	switch {
	case r.schema.HasColumn("board", "parameters"):
		paramExpr = "COALESCE(CAST(parameters AS CHAR), '[]')"
	case r.schema.HasColumn("board", "options"):
		paramExpr = "COALESCE(CAST(options AS CHAR), '[]')"
	}
	updExpr := "created_at"
	if r.schema.HasColumn("board", "updated_at") {
		updExpr = "updated_at"
	}
	q := fmt.Sprintf(
		"SELECT %s, %s, %s, COALESCE(name, ''), %s, %s, created_at, %s FROM `board` ORDER BY created_at ASC, %s ASC",
		idCol, siteExpr, userExpr, descExpr, paramExpr, updExpr, idCol,
	)

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read mysql source boards: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SourceBoard
	for rows.Next() {
		var rawID, rawParams string
		var rawSiteID, rawUserID sql.NullString
		var createdAt, updatedAt sql.NullTime
		var b SourceBoard
		if err := rows.Scan(&rawID, &rawSiteID, &rawUserID, &b.Name, &b.Description, &rawParams, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan mysql source board: %w", err)
		}
		id, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			continue
		}
		b.ID = id
		b.WebsiteID = parseOptionalUUID(rawSiteID)
		b.UserID = parseOptionalUUID(rawUserID)
		b.Widgets = normalizeBoardWidgetsJSON(rawParams)
		b.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		b.UpdatedAt = nonZeroNullTime(updatedAt, b.CreatedAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *mysqlSourceReader) ReadEventBatch(
	ctx context.Context,
	cursorTime time.Time,
	cursorID uuid.UUID,
	limit int,
	filter EventFilter,
) ([]SourceEvent, error) {
	visitExpr := "NULL"
	if r.schema.HasColumn("website_event", "visit_id") {
		visitExpr = "e.visit_id"
	}
	utmSrcExpr := "''"
	if r.schema.HasColumn("website_event", "utm_source") {
		utmSrcExpr = "COALESCE(e.utm_source, '')"
	}
	utmMedExpr := "''"
	if r.schema.HasColumn("website_event", "utm_medium") {
		utmMedExpr = "COALESCE(e.utm_medium, '')"
	}
	utmCampExpr := "''"
	if r.schema.HasColumn("website_event", "utm_campaign") {
		utmCampExpr = "COALESCE(e.utm_campaign, '')"
	}

	hostExpr := "''"
	hasEvHost := r.schema.HasColumn("website_event", "hostname")
	hasSessHost := r.schema.HasColumn("session", "hostname")
	switch {
	case hasEvHost && hasSessHost:
		hostExpr = "COALESCE(NULLIF(e.hostname, ''), s.hostname, '')"
	case hasEvHost:
		hostExpr = "COALESCE(e.hostname, '')"
	case hasSessHost:
		hostExpr = "COALESCE(s.hostname, '')"
	}

	regionExpr := "''"
	switch {
	case r.schema.HasColumn("session", "region"):
		regionExpr = "COALESCE(s.region, '')"
	case r.schema.HasColumn("session", "subdivision1"):
		regionExpr = "COALESCE(s.subdivision1, '')"
	}
	cityExpr := "''"
	if r.schema.HasColumn("session", "city") {
		cityExpr = "COALESCE(s.city, '')"
	}

	whereParts := []string{"(e.created_at, e.event_id) > (?, ?)"}
	args := []any{cursorTime.UTC(), cursorID.String()}
	extraWhere, extraArgs := buildMySQLEventFilterWhere(filter, "e")
	if extraWhere != "" {
		whereParts = append(whereParts, extraWhere)
		args = append(args, extraArgs...)
	}
	args = append(args, limit)

	// #nosec G201 -- 动态列选择与 WHERE 片段均由静态白名单常量及占位符组成，外部值全部经参数绑定传入。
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
		LIMIT ?
	`, visitExpr, utmSrcExpr, utmMedExpr, utmCampExpr, hostExpr, regionExpr, cityExpr, strings.Join(whereParts, " AND "))

	batch, eventIDs, err := r.scanMySQLEventBatch(ctx, q, args, limit)
	if err != nil {
		return nil, err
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

func (r *mysqlSourceReader) scanMySQLEventBatch(
	ctx context.Context,
	query string,
	args []any,
	limit int,
) ([]SourceEvent, []uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("read mysql source website_event batch: %w", err)
	}
	defer func() { _ = rows.Close() }()

	batch := make([]SourceEvent, 0, limit)
	eventIDs := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var (
			rawEvID, rawSiteID, rawSessID string
			rawVisitID                    sql.NullString
			createdAt                     sql.NullTime
			ev                            SourceEvent
		)
		if err := rows.Scan(
			&rawEvID, &rawSiteID, &rawSessID, &rawVisitID, &createdAt,
			&ev.URLPath, &ev.URLQuery, &ev.ReferrerPath, &ev.ReferrerQuery, &ev.ReferrerDomain,
			&ev.PageTitle, &ev.EventType, &ev.EventName, &ev.UTMSource, &ev.UTMMedium, &ev.UTMCampaign,
			&ev.Hostname, &ev.Browser, &ev.OS, &ev.Device, &ev.Screen, &ev.Language, &ev.Country,
			&ev.Region, &ev.City,
		); err != nil {
			return nil, nil, fmt.Errorf("scan mysql source website_event: %w", err)
		}
		evID, err := uuid.Parse(strings.TrimSpace(rawEvID))
		if err != nil {
			continue
		}
		siteID, err := uuid.Parse(strings.TrimSpace(rawSiteID))
		if err != nil {
			continue
		}
		sessID, err := uuid.Parse(strings.TrimSpace(rawSessID))
		if err != nil {
			continue
		}
		ev.EventID = evID
		ev.WebsiteID = siteID
		ev.SessionID = sessID
		ev.VisitID = parseOptionalUUID(rawVisitID)
		ev.CreatedAt = nonZeroNullTime(createdAt, time.Now().UTC())
		batch = append(batch, ev)
		eventIDs = append(eventIDs, evID)
	}
	return batch, eventIDs, rows.Err()
}

func (r *mysqlSourceReader) loadBatchEventProps(ctx context.Context, eventIDs []uuid.UUID) (map[uuid.UUID]json.RawMessage, error) {
	if len(eventIDs) == 0 {
		return nil, nil
	}
	grouped := make(map[uuid.UUID]map[string]any)
	// MySQL 对单条 SQL 参数个数有上限（65535），按每 500 条分片查询 event_data。
	const chunkSize = 500
	for start := 0; start < len(eventIDs); start += chunkSize {
		end := start + chunkSize
		if end > len(eventIDs) {
			end = len(eventIDs)
		}
		if err := r.loadEventPropsChunk(ctx, eventIDs[start:end], grouped); err != nil {
			return nil, err
		}
	}
	return marshalEventPropsMap(grouped), nil
}

func (r *mysqlSourceReader) loadEventPropsChunk(
	ctx context.Context,
	chunk []uuid.UUID,
	grouped map[uuid.UUID]map[string]any,
) error {
	inSQL, inArgs := buildMySQLUUIDIn(chunk)
	// #nosec G202 -- inSQL 仅由重复的 "?" 占位符组成，全部 UUID 值均经参数绑定传入。
	q := "SELECT website_event_id, data_key, string_value, number_value, date_value, data_type FROM `event_data` WHERE website_event_id IN (" + inSQL + ")"
	rows, err := r.db.QueryContext(ctx, q, inArgs...)
	if err != nil {
		return fmt.Errorf("read mysql source event_data: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			rawEvID  string
			key      string
			strVal   sql.NullString
			numVal   sql.NullFloat64
			dateVal  sql.NullTime
			dataType int32
		)
		if err := rows.Scan(&rawEvID, &key, &strVal, &numVal, &dateVal, &dataType); err != nil {
			return fmt.Errorf("scan mysql source event_data: %w", err)
		}
		evID, err := uuid.Parse(strings.TrimSpace(rawEvID))
		if err != nil {
			continue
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
	return rows.Err()
}

func (r *mysqlSourceReader) VerifyWebsiteCounts(ctx context.Context, filter EventFilter) (map[uuid.UUID]VerifyCountRow, error) {
	whereSQL, args := buildMySQLEventFilterWhere(filter, "")
	q := `
		SELECT
			website_id,
			COUNT(*),
			COALESCE(SUM(CASE WHEN COALESCE(event_type, 1) <> 2 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN COALESCE(event_type, 1) = 2 THEN 1 ELSE 0 END), 0),
			COUNT(DISTINCT session_id)
		FROM website_event
	`
	if whereSQL != "" {
		// #nosec G202 -- whereSQL 仅由静态列名与 "?" 占位符组成，全部筛选值经参数绑定传入。
		q += " WHERE " + whereSQL
	}
	q += " GROUP BY website_id"

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("verify mysql source website counts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[uuid.UUID]VerifyCountRow)
	for rows.Next() {
		var rawSiteID string
		var row VerifyCountRow
		if err := rows.Scan(&rawSiteID, &row.TotalEvents, &row.Pageviews, &row.CustomEvents, &row.DistinctSessions); err != nil {
			return nil, fmt.Errorf("scan mysql verify counts: %w", err)
		}
		siteID, err := uuid.Parse(strings.TrimSpace(rawSiteID))
		if err != nil {
			continue
		}
		row.WebsiteID = siteID
		out[siteID] = row
	}
	return out, rows.Err()
}

func buildMySQLUUIDIn(ids []uuid.UUID) (string, []any) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id.String()
	}
	return strings.Join(placeholders, ","), args
}

func buildMySQLEventFilterWhere(filter EventFilter, alias string) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	var parts []string
	var args []any
	if len(filter.WebsiteIDs) > 0 {
		inSQL, inArgs := buildMySQLUUIDIn(filter.WebsiteIDs)
		parts = append(parts, prefix+"website_id IN ("+inSQL+")")
		args = append(args, inArgs...)
	}
	if filter.Since != nil {
		parts = append(parts, prefix+"created_at >= ?")
		args = append(args, filter.Since.UTC())
	}
	if filter.Until != nil {
		parts = append(parts, prefix+"created_at <= ?")
		args = append(args, filter.Until.UTC())
	}
	return strings.Join(parts, " AND "), args
}

func parseOptionalUUID(raw sql.NullString) *uuid.UUID {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil
	}
	parsed, err := uuid.Parse(strings.TrimSpace(raw.String))
	if err != nil {
		return nil
	}
	return &parsed
}

func nonZeroNullTime(nt sql.NullTime, fallback time.Time) time.Time {
	if nt.Valid && !nt.Time.IsZero() {
		return nt.Time.UTC()
	}
	return fallback.UTC()
}
