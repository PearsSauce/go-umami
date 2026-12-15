package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	DialectSQLDumpPG       = "sql-dump-postgres"
	DialectSQLDumpPGCustom = "sql-dump-postgres-custom"
	DialectSQLDumpMySQL    = "sql-dump-mysql"
)

// sqlField 表示从 SQL COPY 或 INSERT 语句解析出的单个字段值（精确区分 NULL 与空字符串）。
type sqlField struct {
	Valid bool
	Text  string
}

type compactSession struct {
	Hostname string
	Browser  string
	OS       string
	Device   string
	Screen   string
	Language string
	Country  string
	Region   string
	City     string
}

// sqlDumpSourceReader 以纯 Go 两阶段流式方式读取 pg_dump（COPY / INSERT）与 mysqldump（INSERT）导出的 .sql / .sql.gz 文件。
// 第一阶段单次扫描：探测表与列结构、加载小体量元数据与 session/event_data 索引、统计事件总量与对账基准，不将 website_event 全量驻留内存；
// 第二阶段单次流式扫描：按批次流式吐出 website_event（支持 --checkpoint-file 按事件序号跳过续传）。
type sqlDumpSourceReader struct {
	filePath string
	schema   SourceSchema

	users       []SourceUser
	teams       []SourceTeam
	teamMembers []SourceTeamMember
	websites    []SourceWebsite
	links       []SourceLink
	segments    []SourceSegment
	boards      []SourceBoard

	sessions        map[uuid.UUID]compactSession
	eventProps      map[uuid.UUID]json.RawMessage
	allVerifyCounts map[uuid.UUID]VerifyCountRow
	allVerifyReady  bool

	// 流式第二阶段状态（单次打开文件，按批次拉取事件，避免重复重读大文件）。
	streamStarted bool
	streamClosed  bool
	streamSkip    int64
	streamSeen    int64
	streamCh      chan SourceEvent
	streamErrCh   chan error
	streamCancel  context.CancelFunc
}

func openSQLDumpSourceReader(ctx context.Context, path string) (*sqlDumpSourceReader, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil, errors.New("source-sql path is empty")
	}
	if _, err := os.Stat(clean); err != nil {
		return nil, fmt.Errorf("stat source-sql %s: %w", clean, err)
	}

	r := &sqlDumpSourceReader{
		filePath:   clean,
		schema:     newSourceSchema(DialectSQLDumpPG),
		sessions:   make(map[uuid.UUID]compactSession),
		eventProps: make(map[uuid.UUID]json.RawMessage),
	}
	if err := r.runMetadataPass(ctx); err != nil {
		return nil, err
	}
	if !r.schema.HasTable("user") || !r.schema.HasTable("website") || !r.schema.HasTable("website_event") {
		return nil, fmt.Errorf("source-sql %s missing core Umami tables (user/website/website_event)", clean)
	}
	return r, nil
}

func (r *sqlDumpSourceReader) Close() {
	if r.streamCancel != nil {
		r.streamCancel()
		r.streamCancel = nil
	}
	r.streamClosed = true
}

func (r *sqlDumpSourceReader) Schema() SourceSchema {
	return r.schema
}

// SetResumeOffset 为基于 SQL 备份文件的流式迁移设置断点跳过条数。
func (r *sqlDumpSourceReader) SetResumeOffset(offset int64) {
	if offset > 0 {
		r.streamSkip = offset
	}
}

// StreamOffset 返回当前第二阶段事件流已消费的总事件偏移量（含断点跳过条数），供断点文件持久化。
func (r *sqlDumpSourceReader) StreamOffset() int64 {
	return r.streamSkip + r.streamSeen
}

func (r *sqlDumpSourceReader) runMetadataPass(ctx context.Context) error {
	rawEventData := make(map[uuid.UUID]map[string]any)
	siteShares := make(map[uuid.UUID]string)
	verifyAgg := make(map[uuid.UUID]*VerifyCountRow)
	verifySessions := make(map[uuid.UUID]map[uuid.UUID]struct{})
	mysqlHint := false
	pgHint := false
	pgCustomHint := false
	tableColOrder := make(map[string][]string)

	err := streamSQLDumpFile(ctx, r.filePath, sqlDumpCallbacks{
		onDialectHint: func(dialect string) {
			switch dialect {
			case DialectMySQL:
				mysqlHint = true
			case DialectPostgres:
				pgHint = true
			case DialectSQLDumpPGCustom:
				pgCustomHint = true
				pgHint = true
			}
		},
		onCreateTable: func(table string, cols []string) {
			tbl := normalizeSQLIdent(table)
			r.registerTableCols(tbl, cols)
			if len(cols) > 0 {
				tableColOrder[tbl] = cols
			}
		},
		onRow: func(table string, cols []string, vals []sqlField) error {
			tbl := normalizeSQLIdent(table)
			if len(cols) == 0 {
				cols = tableColOrder[tbl]
			}
			r.registerTableCols(tbl, cols)
			if len(cols) == 0 {
				return nil
			}
			row := makeRowMap(cols, vals)
			switch tbl {
			case "user":
				if u, ok := decodeSourceUser(row); ok {
					r.users = append(r.users, u)
				}
			case "team":
				if t, ok := decodeSourceTeam(row); ok {
					r.teams = append(r.teams, t)
				}
			case "team_user":
				if m, ok := decodeSourceTeamMember(row); ok {
					r.teamMembers = append(r.teamMembers, m)
				}
			case "website":
				if w, ok := decodeSourceWebsite(row); ok {
					r.websites = append(r.websites, w)
				}
			case "share":
				// Umami v3.5+ 将站点公开分享短码拆分至 share 表（share_type = 1）。
				if entityID, ok := parseRowUUID(row, "entity_id"); ok {
					shareType := parseRowInt(row, "share_type", 1)
					slug := strings.TrimSpace(rowTextOr(row, "slug", ""))
					if shareType == 1 && slug != "" {
						if _, exists := siteShares[entityID]; !exists {
							siteShares[entityID] = slug
						}
					}
				}
			case "link":
				if l, ok := decodeSourceLink(row, "link"); ok {
					r.links = append(r.links, l)
				}
			case "pixel":
				if p, ok := decodeSourceLink(row, "pixel"); ok {
					r.links = append(r.links, p)
				}
			case "segment":
				if s, ok := decodeSourceSegment(row); ok {
					r.segments = append(r.segments, s)
				}
			case "board":
				if b, ok := decodeSourceBoard(row); ok {
					r.boards = append(r.boards, b)
				}
			case "session":
				if id, sess, ok := decodeCompactSession(row); ok {
					r.sessions[id] = sess
				}
			case "event_data":
				accumulateEventDataRow(row, rawEventData)
			case "website_event":
				// 顺带在第一阶段累计无时间窗过滤的全量站点对账计数，避免 CountAll 与 --verify 重复解压扫描大文件。
				siteID, okSite := parseRowUUID(row, "website_id")
				sessID, okSess := parseRowUUID(row, "session_id")
				if okSite && okSess {
					agg, exists := verifyAgg[siteID]
					if !exists {
						agg = &VerifyCountRow{WebsiteID: siteID}
						verifyAgg[siteID] = agg
						verifySessions[siteID] = make(map[uuid.UUID]struct{})
					}
					agg.TotalEvents++
					if parseRowInt(row, "event_type", 1) == 2 {
						agg.CustomEvents++
					} else {
						agg.Pageviews++
					}
					verifySessions[siteID][sessID] = struct{}{}
				}
			}
			return nil
		},
	})
	if err != nil {
		return err
	}

	for i := range r.websites {
		if r.websites[i].ShareID == "" {
			if slug, ok := siteShares[r.websites[i].ID]; ok {
				r.websites[i].ShareID = slug
			}
		}
	}

	r.allVerifyCounts = make(map[uuid.UUID]VerifyCountRow, len(verifyAgg))
	for siteID, agg := range verifyAgg {
		agg.DistinctSessions = int64(len(verifySessions[siteID]))
		r.allVerifyCounts[siteID] = *agg
	}
	r.allVerifyReady = true

	switch {
	case pgCustomHint:
		r.schema.Dialect = DialectSQLDumpPGCustom
	case mysqlHint && !pgHint:
		r.schema.Dialect = DialectSQLDumpMySQL
	default:
		r.schema.Dialect = DialectSQLDumpPG
	}
	r.eventProps = marshalEventPropsMap(rawEventData)
	return nil
}

func (r *sqlDumpSourceReader) registerTableCols(tbl string, cols []string) {
	if tbl == "" {
		return
	}
	r.schema.Tables[tbl] = true
	if r.schema.Columns[tbl] == nil {
		r.schema.Columns[tbl] = make(map[string]bool)
	}
	for _, c := range cols {
		if nc := normalizeSQLIdent(c); nc != "" {
			r.schema.Columns[tbl][nc] = true
		}
	}
}

func (r *sqlDumpSourceReader) CountAll(ctx context.Context, filter EventFilter) (SourceCounts, error) {
	var c SourceCounts
	c.Users = int64(len(r.users))
	c.Teams = int64(len(r.teams))
	c.TeamMembers = int64(len(r.teamMembers))

	siteFilter := uuidSliceToSet(filter.WebsiteIDs)
	for _, w := range r.websites {
		if len(siteFilter) == 0 || siteFilter[w.ID] {
			c.Websites++
		}
	}
	for _, l := range r.links {
		if l.Kind == "pixel" {
			c.Pixels++
		} else {
			c.Links++
		}
	}
	for _, s := range r.segments {
		if len(siteFilter) == 0 || siteFilter[s.WebsiteID] {
			c.Segments++
		}
	}
	c.Boards = int64(len(r.boards))

	// 流式统计满足过滤条件的事件数，无需把事件装入内存。
	verifyMap, err := r.VerifyWebsiteCounts(ctx, filter)
	if err != nil {
		return c, err
	}
	for _, v := range verifyMap {
		c.Events += v.TotalEvents
	}
	return c, nil
}

func (r *sqlDumpSourceReader) ListUsers(context.Context) ([]SourceUser, error) {
	return append([]SourceUser(nil), r.users...), nil
}

func (r *sqlDumpSourceReader) ListTeams(context.Context) ([]SourceTeam, error) {
	return append([]SourceTeam(nil), r.teams...), nil
}

func (r *sqlDumpSourceReader) ListTeamMembers(context.Context) ([]SourceTeamMember, error) {
	return append([]SourceTeamMember(nil), r.teamMembers...), nil
}

func (r *sqlDumpSourceReader) ListWebsites(_ context.Context, websiteIDs []uuid.UUID) ([]SourceWebsite, error) {
	if len(websiteIDs) == 0 {
		return append([]SourceWebsite(nil), r.websites...), nil
	}
	allowed := uuidSliceToSet(websiteIDs)
	var out []SourceWebsite
	for _, w := range r.websites {
		if allowed[w.ID] {
			out = append(out, w)
		}
	}
	return out, nil
}

func (r *sqlDumpSourceReader) ListLinks(context.Context) ([]SourceLink, error) {
	return append([]SourceLink(nil), r.links...), nil
}

func (r *sqlDumpSourceReader) ListSegments(_ context.Context, websiteIDs []uuid.UUID) ([]SourceSegment, error) {
	if len(websiteIDs) == 0 {
		return append([]SourceSegment(nil), r.segments...), nil
	}
	allowed := uuidSliceToSet(websiteIDs)
	var out []SourceSegment
	for _, s := range r.segments {
		if allowed[s.WebsiteID] {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *sqlDumpSourceReader) ListBoards(context.Context) ([]SourceBoard, error) {
	return append([]SourceBoard(nil), r.boards...), nil
}

func (r *sqlDumpSourceReader) startEventStream(ctx context.Context, filter EventFilter) {
	streamCtx, cancel := context.WithCancel(ctx)
	r.streamCancel = cancel
	r.streamStarted = true
	r.streamCh = make(chan SourceEvent, 1024)
	r.streamErrCh = make(chan error, 1)

	siteFilter := uuidSliceToSet(filter.WebsiteIDs)
	tableColOrder := make(map[string][]string)

	go func() {
		defer close(r.streamCh)
		defer close(r.streamErrCh)

		var seen int64
		err := streamSQLDumpFile(streamCtx, r.filePath, sqlDumpCallbacks{
			onCreateTable: func(table string, cols []string) {
				tbl := normalizeSQLIdent(table)
				if tbl == "website_event" && len(cols) > 0 {
					tableColOrder[tbl] = cols
				}
			},
			onRow: func(table string, cols []string, vals []sqlField) error {
				tbl := normalizeSQLIdent(table)
				if tbl != "website_event" {
					return nil
				}
				if len(cols) == 0 {
					cols = tableColOrder[tbl]
				}
				if len(cols) == 0 {
					return nil
				}
				row := makeRowMap(cols, vals)
				ev, ok := r.decodeSourceEvent(row)
				if !ok {
					return nil
				}
				if !matchEventFilter(ev.WebsiteID, ev.CreatedAt, siteFilter, filter.Since, filter.Until) {
					return nil
				}
				seen++
				if seen <= r.streamSkip {
					return nil
				}
				select {
				case <-streamCtx.Done():
					return streamCtx.Err()
				case r.streamCh <- ev:
					return nil
				}
			},
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			r.streamErrCh <- err
		}
	}()
}

func (r *sqlDumpSourceReader) ReadEventBatch(
	ctx context.Context,
	_ time.Time,
	_ uuid.UUID,
	limit int,
	filter EventFilter,
) ([]SourceEvent, error) {
	if r.streamClosed {
		return nil, nil
	}
	if !r.streamStarted {
		r.startEventStream(ctx, filter)
	}

	batch := make([]SourceEvent, 0, limit)
	for len(batch) < limit {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case ev, ok := <-r.streamCh:
			if !ok {
				r.streamClosed = true
				if err, hasErr := <-r.streamErrCh; hasErr && err != nil {
					return nil, err
				}
				return batch, nil
			}
			r.streamSeen++
			batch = append(batch, ev)
		}
	}
	return batch, nil
}

func (r *sqlDumpSourceReader) VerifyWebsiteCounts(ctx context.Context, filter EventFilter) (map[uuid.UUID]VerifyCountRow, error) {
	// 无时间窗过滤时直接复用第一阶段全量扫描的精确聚合结果，省去大文件的重复解压与解析开销。
	if r.allVerifyReady && filter.Since == nil && filter.Until == nil {
		siteFilter := uuidSliceToSet(filter.WebsiteIDs)
		out := make(map[uuid.UUID]VerifyCountRow, len(r.allVerifyCounts))
		for siteID, row := range r.allVerifyCounts {
			if len(siteFilter) > 0 && !siteFilter[siteID] {
				continue
			}
			out[siteID] = row
		}
		return out, nil
	}

	siteFilter := uuidSliceToSet(filter.WebsiteIDs)
	tableColOrder := make(map[string][]string)
	counts := make(map[uuid.UUID]*VerifyCountRow)
	sessionsBySite := make(map[uuid.UUID]map[uuid.UUID]struct{})

	err := streamSQLDumpFile(ctx, r.filePath, sqlDumpCallbacks{
		onCreateTable: func(table string, cols []string) {
			tbl := normalizeSQLIdent(table)
			if tbl == "website_event" && len(cols) > 0 {
				tableColOrder[tbl] = cols
			}
		},
		onRow: func(table string, cols []string, vals []sqlField) error {
			tbl := normalizeSQLIdent(table)
			if tbl != "website_event" {
				return nil
			}
			if len(cols) == 0 {
				cols = tableColOrder[tbl]
			}
			if len(cols) == 0 {
				return nil
			}
			row := makeRowMap(cols, vals)
			siteID, ok := parseRowUUID(row, "website_id")
			if !ok {
				return nil
			}
			sessID, ok := parseRowUUID(row, "session_id")
			if !ok {
				return nil
			}
			ts, ok := parseRowTime(row, "created_at")
			if !ok {
				return nil
			}
			if !matchEventFilter(siteID, ts, siteFilter, filter.Since, filter.Until) {
				return nil
			}

			agg, exists := counts[siteID]
			if !exists {
				agg = &VerifyCountRow{WebsiteID: siteID}
				counts[siteID] = agg
				sessionsBySite[siteID] = make(map[uuid.UUID]struct{})
			}
			agg.TotalEvents++
			evType := parseRowInt(row, "event_type", 1)
			if evType == 2 {
				agg.CustomEvents++
			} else {
				agg.Pageviews++
			}
			sessionsBySite[siteID][sessID] = struct{}{}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}

	out := make(map[uuid.UUID]VerifyCountRow, len(counts))
	for siteID, agg := range counts {
		agg.DistinctSessions = int64(len(sessionsBySite[siteID]))
		out[siteID] = *agg
	}
	return out, nil
}

func (r *sqlDumpSourceReader) decodeSourceEvent(row map[string]sqlField) (SourceEvent, bool) {
	evID, ok := parseRowUUID(row, "event_id")
	if !ok {
		return SourceEvent{}, false
	}
	siteID, ok := parseRowUUID(row, "website_id")
	if !ok {
		return SourceEvent{}, false
	}
	sessID, ok := parseRowUUID(row, "session_id")
	if !ok {
		return SourceEvent{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}

	ev := SourceEvent{
		EventID:        evID,
		WebsiteID:      siteID,
		SessionID:      sessID,
		CreatedAt:      createdAt,
		URLPath:        rowTextOr(row, "url_path", "/"),
		URLQuery:       rowTextOr(row, "url_query", ""),
		ReferrerPath:   rowTextOr(row, "referrer_path", ""),
		ReferrerQuery:  rowTextOr(row, "referrer_query", ""),
		ReferrerDomain: rowTextOr(row, "referrer_domain", ""),
		PageTitle:      rowTextOr(row, "page_title", ""),
		EventType:      int16(parseRowInt(row, "event_type", 1)),
		EventName:      rowTextOr(row, "event_name", ""),
		UTMSource:      rowTextOr(row, "utm_source", ""),
		UTMMedium:      rowTextOr(row, "utm_medium", ""),
		UTMCampaign:    rowTextOr(row, "utm_campaign", ""),
		Hostname:       rowTextOr(row, "hostname", ""),
	}
	if vid, hasV := parseRowUUID(row, "visit_id"); hasV {
		ev.VisitID = &vid
	}
	if sess, ok := r.sessions[sessID]; ok {
		if ev.Hostname == "" {
			ev.Hostname = sess.Hostname
		}
		ev.Browser = sess.Browser
		ev.OS = sess.OS
		ev.Device = sess.Device
		ev.Screen = sess.Screen
		ev.Language = sess.Language
		ev.Country = sess.Country
		ev.Region = sess.Region
		ev.City = sess.City
	}
	if props, ok := r.eventProps[evID]; ok {
		ev.Props = props
	}
	return ev, true
}

// =============================================================================
// 纯 Go SQL 备份文件流式解析引擎（支持 .sql 与 .sql.gz、PG COPY/INSERT 与 MySQL INSERT）
// =============================================================================

type sqlDumpCallbacks struct {
	onDialectHint func(dialect string)
	onCreateTable func(table string, cols []string)
	onRow         func(table string, cols []string, vals []sqlField) error
}

func openDumpReader(ctx context.Context, path string) (io.Closer, *bufio.Reader, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open sql dump %s: %w", path, err)
	}
	br := bufio.NewReaderSize(f, 256*1024)
	var baseCloser io.Closer = f

	magic, peekErr := br.Peek(2)
	if peekErr == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gzErr := gzip.NewReader(br)
		if gzErr != nil {
			_ = f.Close()
			return nil, nil, "", fmt.Errorf("open gzip sql dump %s: %w", path, gzErr)
		}
		baseCloser = multiCloser{gz, f}
		br = bufio.NewReaderSize(gz, 256*1024)
	}

	// 自动识别 PostgreSQL Custom 二进制归档（pg_dump -Fc / PGDMP，常见于 1Panel、宝塔等面板导出的 .sql.gz）。
	pgMagic, pgPeekErr := br.Peek(5)
	if pgPeekErr == nil && string(pgMagic) == "PGDMP" {
		pgRestoreBin, lookErr := exec.LookPath("pg_restore")
		if lookErr != nil {
			_ = baseCloser.Close()
			return nil, nil, "", fmt.Errorf(
				"source-sql %s is a PostgreSQL custom binary archive (PGDMP), which requires pg_restore in PATH (or pre-convert via pg_restore -f plain.sql): %w",
				path, lookErr,
			)
		}
		cmdCtx, cancel := context.WithCancel(ctx)
		// #nosec G204 -- pgRestoreBin 由 exec.LookPath("pg_restore") 解析，参数固定为静态常量，无外部输入拼接。
		cmd := exec.CommandContext(cmdCtx, pgRestoreBin, "--no-owner", "--no-acl", "-f", "-")
		stdinPipe, pipeErr := cmd.StdinPipe()
		if pipeErr != nil {
			cancel()
			_ = baseCloser.Close()
			return nil, nil, "", fmt.Errorf("create pg_restore stdin pipe: %w", pipeErr)
		}
		stdoutPipe, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			cancel()
			_ = baseCloser.Close()
			return nil, nil, "", fmt.Errorf("create pg_restore stdout pipe: %w", pipeErr)
		}
		stderrBuf := &limitedBuffer{maxBytes: 4096}
		cmd.Stderr = stderrBuf

		if startErr := cmd.Start(); startErr != nil {
			cancel()
			_ = baseCloser.Close()
			return nil, nil, "", fmt.Errorf("start pg_restore for %s: %w", path, startErr)
		}

		feedErrCh := make(chan error, 1)
		go func() {
			_, copyErr := io.Copy(stdinPipe, br)
			closeErr := stdinPipe.Close()
			if copyErr != nil {
				feedErrCh <- copyErr
				return
			}
			feedErrCh <- closeErr
		}()

		closer := &pgRestoreStreamCloser{
			cancel:     cancel,
			cmd:        cmd,
			stdout:     stdoutPipe,
			baseCloser: baseCloser,
			feedErrCh:  feedErrCh,
			stderrBuf:  stderrBuf,
		}
		return closer, bufio.NewReaderSize(stdoutPipe, 256*1024), DialectSQLDumpPGCustom, nil
	}

	return baseCloser, br, "", nil
}

type limitedBuffer struct {
	buf      bytes.Buffer
	maxBytes int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.maxBytes {
		rem := b.maxBytes - b.buf.Len()
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

type pgRestoreStreamCloser struct {
	once       sync.Once
	cancel     context.CancelFunc
	cmd        *exec.Cmd
	stdout     io.ReadCloser
	baseCloser io.Closer
	feedErrCh  <-chan error
	stderrBuf  *limitedBuffer
	closeErr   error
}

func (c *pgRestoreStreamCloser) abort() {
	c.cancel()
}

func (c *pgRestoreStreamCloser) Close() error {
	c.once.Do(func() {
		_ = c.stdout.Close()
		waitErr := c.cmd.Wait()
		// pg_restore 进程已退出，stdin 管道读端由内核关闭，喂流协程会在下一次写入或 EOF 时立即返回；
		// 先等待喂流协程结束再关闭底层 gzip/file，避免 -race 下并发读写与关闭竞态。
		feedErr := <-c.feedErrCh
		baseErr := c.baseCloser.Close()
		c.cancel()

		// 优先透出底层压缩流损坏错误（例如 flate: corrupt input），避免被 pg_restore 的 EOF 表象掩盖根因。
		if feedErr != nil && !errors.Is(feedErr, io.ErrClosedPipe) && !strings.Contains(feedErr.Error(), "broken pipe") {
			c.closeErr = fmt.Errorf("stream input to pg_restore: %w", feedErr)
			return
		}
		if waitErr != nil {
			stderrMsg := c.stderrBuf.String()
			if stderrMsg != "" {
				c.closeErr = fmt.Errorf("pg_restore failed (%w): %s", waitErr, stderrMsg)
			} else {
				c.closeErr = fmt.Errorf("pg_restore failed: %w", waitErr)
			}
			return
		}
		if baseErr != nil {
			c.closeErr = baseErr
		}
	})
	return c.closeErr
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var firstErr error
	for _, c := range m {
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// streamSQLDumpFile 按流式逐行状态机解析 PostgreSQL（纯文本 SQL 与 PGDMP Custom 归档）与 MySQL 备份脚本，不限制单行长度。
func streamSQLDumpFile(ctx context.Context, path string, cb sqlDumpCallbacks) error {
	closer, br, detectedDialect, err := openDumpReader(ctx, path)
	if err != nil {
		return err
	}
	closed := false
	closeOnce := func(aborted bool) error {
		if closed {
			return nil
		}
		closed = true
		if aborted {
			if pgc, ok := closer.(*pgRestoreStreamCloser); ok {
				pgc.abort()
			}
		}
		return closer.Close()
	}
	defer func() { _ = closeOnce(true) }()

	if detectedDialect != "" && cb.onDialectHint != nil {
		cb.onDialectHint(detectedDialect)
	}

	var (
		inCopy       bool
		copyTable    string
		copyCols     []string
		inCreate     bool
		createTable  string
		createBuf    strings.Builder
		inInsert     bool
		insertBuf    strings.Builder
		inBlockComm  bool
	)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := br.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("read sql dump %s: %w", path, readErr)
		}
		if len(line) == 0 && errors.Is(readErr, io.EOF) {
			break
		}

		trimmedLine := strings.TrimRight(line, "\r\n")

		// 1. PostgreSQL COPY ... FROM stdin 数据块模式（严格保留原始空白与制表符）。
		if inCopy {
			if trimmedLine == `\.` {
				inCopy = false
				copyTable = ""
				copyCols = nil
			} else if cb.onRow != nil {
				vals := parsePGCopyLine(trimmedLine)
				if err := cb.onRow(copyTable, copyCols, vals); err != nil {
					return err
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		// 2. 跨行 INSERT 语句收集模式。
		if inInsert {
			insertBuf.WriteString(line)
			if endsWithSemicolonOutsideQuotes(insertBuf.String()) {
				if err := processInsertStatement(insertBuf.String(), cb); err != nil {
					return err
				}
				insertBuf.Reset()
				inInsert = false
			}
			if errors.Is(readErr, io.EOF) {
				if inInsert && insertBuf.Len() > 0 {
					if err := processInsertStatement(insertBuf.String(), cb); err != nil {
						return err
					}
				}
				break
			}
			continue
		}

		// 3. 跨行 CREATE TABLE 语句收集模式（供无列清单 mysqldump INSERT 定位列序）。
		if inCreate {
			createBuf.WriteString(line)
			if strings.Contains(trimmedLine, ";") {
				if cb.onCreateTable != nil {
					cols := extractCreateTableColumns(createBuf.String())
					cb.onCreateTable(createTable, cols)
				}
				createBuf.Reset()
				inCreate = false
				createTable = ""
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		clean := strings.TrimSpace(trimmedLine)
		if clean == "" {
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		// 跳过注释行与 MySQL/PG 头部提示。
		if inBlockComm {
			if strings.Contains(clean, "*/") {
				inBlockComm = false
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}
		if strings.HasPrefix(clean, "--") || strings.HasPrefix(clean, "#") {
			if cb.onDialectHint != nil {
				lower := strings.ToLower(clean)
				if strings.Contains(lower, "mysql dump") || strings.Contains(lower, "mariadb dump") {
					cb.onDialectHint(DialectMySQL)
				} else if strings.Contains(lower, "postgresql database dump") {
					cb.onDialectHint(DialectPostgres)
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}
		if strings.HasPrefix(clean, "/*") {
			if cb.onDialectHint != nil && strings.HasPrefix(clean, "/*!") {
				cb.onDialectHint(DialectMySQL)
			}
			if !strings.Contains(clean, "*/") {
				inBlockComm = true
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		upperPrefix := strings.ToUpper(clean)

		// 4. 检测 PostgreSQL COPY ... FROM stdin;
		if strings.HasPrefix(upperPrefix, "COPY ") && strings.Contains(upperPrefix, " FROM STDIN") {
			if tbl, cols, ok := parsePGCopyHeader(clean); ok {
				if cb.onDialectHint != nil {
					cb.onDialectHint(DialectPostgres)
				}
				inCopy = true
				copyTable = tbl
				copyCols = cols
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		// 5. 检测 CREATE TABLE 语句提取列顺序。
		if strings.HasPrefix(upperPrefix, "CREATE TABLE") {
			if tbl, ok := parseCreateTableName(clean); ok {
				if cb.onDialectHint != nil && strings.Contains(clean, "`") {
					cb.onDialectHint(DialectMySQL)
				}
				createBuf.Reset()
				createBuf.WriteString(line)
				if strings.Contains(trimmedLine, ";") {
					if cb.onCreateTable != nil {
						cb.onCreateTable(tbl, extractCreateTableColumns(createBuf.String()))
					}
					createBuf.Reset()
				} else {
					inCreate = true
					createTable = tbl
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			continue
		}

		// 6. 检测 INSERT [IGNORE] INTO 语句（兼容 PG --inserts 与 MySQL 多行大块 INSERT）。
		if strings.HasPrefix(upperPrefix, "INSERT ") {
			if cb.onDialectHint != nil && strings.Contains(clean, "`") {
				cb.onDialectHint(DialectMySQL)
			}
			if endsWithSemicolonOutsideQuotes(line) {
				if err := processInsertStatement(line, cb); err != nil {
					return err
				}
			} else {
				inInsert = true
				insertBuf.Reset()
				insertBuf.WriteString(line)
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	if closeErr := closeOnce(false); closeErr != nil {
		return fmt.Errorf("finalize sql dump %s: %w", path, closeErr)
	}
	if inCopy {
		return fmt.Errorf("sql dump %s ended unexpectedly inside COPY %s block (possible truncated archive)", path, copyTable)
	}
	return nil
}

// endsWithSemicolonOutsideQuotes 判断累计 SQL 语句是否以单引号之外的分号结束，避免多行文本中内嵌分号误截断。
func endsWithSemicolonOutsideQuotes(stmt string) bool {
	trimmed := strings.TrimSpace(stmt)
	if !strings.HasSuffix(trimmed, ";") {
		return false
	}
	inSingle := false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if inSingle {
			if ch == '\\' && i+1 < len(trimmed) {
				i++
				continue
			}
			if ch == '\'' {
				if i+1 < len(trimmed) && trimmed[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if ch == '\'' {
			inSingle = true
		}
	}
	return !inSingle
}

// parsePGCopyHeader 解析 `COPY public."user" (user_id, username, ...) FROM stdin;`。
func parsePGCopyHeader(line string) (string, []string, bool) {
	upper := strings.ToUpper(line)
	fromIdx := strings.Index(upper, " FROM STDIN")
	if fromIdx < 0 {
		return "", nil, false
	}
	head := strings.TrimSpace(line[len("COPY "):fromIdx])
	openParen := strings.IndexByte(head, '(')
	closeParen := strings.LastIndexByte(head, ')')
	if openParen < 0 || closeParen <= openParen {
		return normalizeSQLIdent(head), nil, true
	}
	table := normalizeSQLIdent(head[:openParen])
	colParts := strings.Split(head[openParen+1:closeParen], ",")
	cols := make([]string, 0, len(colParts))
	for _, p := range colParts {
		if c := normalizeSQLIdent(p); c != "" {
			cols = append(cols, c)
		}
	}
	return table, cols, table != ""
}

// parsePGCopyLine 解析 PostgreSQL COPY TEXT 格式的单行制表符分隔记录，严格区分 \N（NULL）与字面量 \\N。
func parsePGCopyLine(line string) []sqlField {
	rawCols := strings.Split(line, "\t")
	out := make([]sqlField, len(rawCols))
	for i, raw := range rawCols {
		if raw == `\N` {
			out[i] = sqlField{Valid: false}
			continue
		}
		out[i] = sqlField{Valid: true, Text: unescapePGCopyField(raw)}
	}
	return out
}

func unescapePGCopyField(raw string) string {
	if !strings.ContainsRune(raw, '\\') {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' || i+1 >= len(raw) {
			b.WriteByte(raw[i])
			continue
		}
		i++
		switch raw[i] {
		case '\\':
			b.WriteByte('\\')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		default:
			b.WriteByte(raw[i])
		}
	}
	return b.String()
}

func parseCreateTableName(clean string) (string, bool) {
	rest := strings.TrimSpace(clean[len("CREATE TABLE"):])
	upperRest := strings.ToUpper(rest)
	if strings.HasPrefix(upperRest, "IF NOT EXISTS") {
		rest = strings.TrimSpace(rest[len("IF NOT EXISTS"):])
	}
	end := strings.IndexAny(rest, " (\t\r\n")
	if end <= 0 {
		return "", false
	}
	tbl := normalizeSQLIdent(rest[:end])
	return tbl, tbl != ""
}

// extractCreateTableColumns 从 CREATE TABLE (...) 定义体中按声明顺序提取列名。
func extractCreateTableColumns(stmt string) []string {
	openIdx := strings.IndexByte(stmt, '(')
	closeIdx := strings.LastIndexByte(stmt, ')')
	if openIdx < 0 || closeIdx <= openIdx {
		return nil
	}
	body := stmt[openIdx+1 : closeIdx]
	items := splitTopLevelCSV(body)
	var cols []string
	for _, item := range items {
		line := strings.TrimSpace(item)
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "PRIMARY ") ||
			strings.HasPrefix(upper, "UNIQUE ") ||
			strings.HasPrefix(upper, "KEY ") ||
			strings.HasPrefix(upper, "INDEX ") ||
			strings.HasPrefix(upper, "FULLTEXT ") ||
			strings.HasPrefix(upper, "SPATIAL ") ||
			strings.HasPrefix(upper, "CONSTRAINT ") ||
			strings.HasPrefix(upper, "FOREIGN ") ||
			strings.HasPrefix(upper, "CHECK ") ||
			strings.HasPrefix(upper, "CHECK(") {
			continue
		}
		tokEnd := strings.IndexAny(line, " \t\r\n")
		if tokEnd <= 0 {
			continue
		}
		if col := normalizeSQLIdent(line[:tokEnd]); col != "" {
			cols = append(cols, col)
		}
	}
	return cols
}

func splitTopLevelCSV(s string) []string {
	var (
		parts   []string
		start   int
		depth   int
		inQuote byte
	)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == '\\' && inQuote == '\'' && i+1 < len(s) {
				i++
				continue
			}
			if ch == inQuote {
				if i+1 < len(s) && s[i+1] == inQuote {
					i++
					continue
				}
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			inQuote = ch
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}

// processInsertStatement 解析单条或超长多元组 INSERT INTO 语句并逐条回调 onRow。
func processInsertStatement(stmt string, cb sqlDumpCallbacks) error {
	if cb.onRow == nil {
		return nil
	}
	table, cols, valuesBody, ok := parseInsertHeader(stmt)
	if !ok {
		return nil
	}
	return streamInsertTuples(valuesBody, func(vals []sqlField) error {
		return cb.onRow(table, cols, vals)
	})
}

func parseInsertHeader(stmt string) (string, []string, string, bool) {
	// 定位顶层 VALUES 关键字（避开表名或字符串中的 values 字样）。
	trimmed := strings.TrimSpace(stmt)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "INSERT ") {
		return "", nil, "", false
	}
	pos := len("INSERT ")
	rest := strings.TrimSpace(trimmed[pos:])
	upperRest := strings.ToUpper(rest)
	if strings.HasPrefix(upperRest, "IGNORE ") {
		rest = strings.TrimSpace(rest[len("IGNORE "):])
		upperRest = strings.ToUpper(rest)
	}
	if !strings.HasPrefix(upperRest, "INTO ") {
		return "", nil, "", false
	}
	rest = strings.TrimSpace(rest[len("INTO "):])

	valIdx := findValuesKeyword(rest)
	if valIdx < 0 {
		return "", nil, "", false
	}
	head := strings.TrimSpace(rest[:valIdx])
	valuesBody := strings.TrimSpace(rest[valIdx+len("VALUES"):])

	var (
		table string
		cols  []string
	)
	if openParen := strings.IndexByte(head, '('); openParen >= 0 {
		closeParen := strings.LastIndexByte(head, ')')
		if closeParen <= openParen {
			return "", nil, "", false
		}
		table = normalizeSQLIdent(head[:openParen])
		for _, p := range strings.Split(head[openParen+1:closeParen], ",") {
			if c := normalizeSQLIdent(p); c != "" {
				cols = append(cols, c)
			}
		}
	} else {
		table = normalizeSQLIdent(head)
	}
	return table, cols, valuesBody, table != ""
}

func findValuesKeyword(s string) int {
	var (
		inQuote byte
		depth   int
	)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '`', '\'':
			inQuote = ch
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && i+6 <= len(s) && strings.EqualFold(s[i:i+6], "VALUES") {
				beforeOK := i == 0 || isSQLWordBoundary(s[i-1])
				afterOK := i+6 == len(s) || isSQLWordBoundary(s[i+6])
				if beforeOK && afterOK {
					return i
				}
			}
		}
	}
	return -1
}

func isSQLWordBoundary(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '(' || ch == ')' || ch == ',' || ch == ';'
}

// streamInsertTuples 以 O(1) 额外内存流式解析 VALUES (...), (...), ...; 中的每个值元组。
func streamInsertTuples(body string, onTuple func([]sqlField) error) error {
	i := 0
	n := len(body)
	for i < n {
		// 跳过空白与元组间逗号，定位下一个 '('。
		for i < n && (body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n' || body[i] == ',') {
			i++
		}
		if i >= n || body[i] == ';' {
			break
		}
		if body[i] != '(' {
			// 遇到 ON CONFLICT / ON DUPLICATE KEY 等尾随子句则结束元组扫描。
			break
		}
		i++ // 跳过 '('

		var tuple []sqlField
		for i < n {
			for i < n && (body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n') {
				i++
			}
			if i >= n {
				break
			}
			if body[i] == ')' {
				i++
				break
			}

			val, nextPos := parseSQLValueToken(body, i)
			tuple = append(tuple, val)
			i = nextPos

			for i < n && (body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n') {
				i++
			}
			if i < n && body[i] == ',' {
				i++
				continue
			}
			if i < n && body[i] == ')' {
				i++
				break
			}
		}
		if len(tuple) > 0 {
			if err := onTuple(tuple); err != nil {
				return err
			}
		}
	}
	return nil
}

// parseSQLValueToken 解析元组内单个值（单引号字符串、PG E'...'、NULL、数字、布尔与可选 ::type 转换后缀）。
func parseSQLValueToken(s string, start int) (sqlField, int) {
	i := start
	n := len(s)

	// 处理 PostgreSQL E'...' 转义字符串字面量。
	isEscapeStr := false
	if i+1 < n && (s[i] == 'E' || s[i] == 'e') && s[i+1] == '\'' {
		isEscapeStr = true
		i++
	}

	if i < n && s[i] == '\'' {
		i++
		var b strings.Builder
		for i < n {
			ch := s[i]
			if ch == '\\' && i+1 < n {
				// MySQL 默认与 PG E'...' 均采用反斜杠转义。
				next := s[i+1]
				switch next {
				case '\'':
					b.WriteByte('\'')
					i += 2
					continue
				case '"':
					b.WriteByte('"')
					i += 2
					continue
				case '\\':
					b.WriteByte('\\')
					i += 2
					continue
				case 'n':
					b.WriteByte('\n')
					i += 2
					continue
				case 'r':
					b.WriteByte('\r')
					i += 2
					continue
				case 't':
					b.WriteByte('\t')
					i += 2
					continue
				case '0':
					b.WriteByte(0)
					i += 2
					continue
				case 'b':
					b.WriteByte('\b')
					i += 2
					continue
				case 'Z':
					b.WriteByte(0x1a)
					i += 2
					continue
				default:
					if isEscapeStr {
						b.WriteByte(next)
						i += 2
						continue
					}
				}
			}
			if ch == '\'' {
				if i+1 < n && s[i+1] == '\'' {
					b.WriteByte('\'')
					i += 2
					continue
				}
				i++
				break
			}
			b.WriteByte(ch)
			i++
		}
		i = skipOptionalPGTypeCast(s, i)
		return sqlField{Valid: true, Text: b.String()}, i
	}

	// 非引号值（NULL、数字、布尔、函数调用等），扫描到顶层 ',' 或 ')'。
	tokStart := i
	depth := 0
	for i < n {
		ch := s[i]
		if ch == '(' {
			depth++
		} else if ch == ')' {
			if depth == 0 {
				break
			}
			depth--
		} else if ch == ',' && depth == 0 {
			break
		}
		i++
	}
	raw := strings.TrimSpace(s[tokStart:i])
	if castIdx := strings.Index(raw, "::"); castIdx >= 0 {
		raw = strings.TrimSpace(raw[:castIdx])
	}
	if strings.EqualFold(raw, "NULL") || raw == "" {
		return sqlField{Valid: false}, i
	}
	return sqlField{Valid: true, Text: raw}, i
}

func skipOptionalPGTypeCast(s string, pos int) int {
	n := len(s)
	i := pos
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i+1 >= n || s[i] != ':' || s[i+1] != ':' {
		return pos
	}
	// 跳过 ::timestamp with time zone / ::jsonb 等 PG 类型后缀直到顶层逗号或右括号。
	depth := 0
	for i < n {
		ch := s[i]
		if ch == '(' {
			depth++
		} else if ch == ')' {
			if depth == 0 {
				break
			}
			depth--
		} else if ch == ',' && depth == 0 {
			break
		}
		i++
	}
	return i
}

// =============================================================================
// 行记录解码辅助函数
// =============================================================================

func normalizeSQLIdent(raw string) string {
	s := strings.TrimSpace(raw)
	if dot := strings.LastIndexByte(s, '.'); dot >= 0 {
		s = s[dot+1:]
	}
	s = strings.Trim(s, "`\"[] \t\r\n")
	return strings.ToLower(s)
}

func makeRowMap(cols []string, vals []sqlField) map[string]sqlField {
	n := len(cols)
	if len(vals) < n {
		n = len(vals)
	}
	m := make(map[string]sqlField, n)
	for i := 0; i < n; i++ {
		m[normalizeSQLIdent(cols[i])] = vals[i]
	}
	return m
}

func rowTextOr(row map[string]sqlField, key, fallback string) string {
	f, ok := row[key]
	if !ok || !f.Valid {
		return fallback
	}
	return f.Text
}

func parseRowUUID(row map[string]sqlField, key string) (uuid.UUID, bool) {
	f, ok := row[key]
	if !ok || !f.Valid || strings.TrimSpace(f.Text) == "" {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(strings.TrimSpace(f.Text))
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

func parseRowTime(row map[string]sqlField, key string) (time.Time, bool) {
	f, ok := row[key]
	if !ok || !f.Valid || strings.TrimSpace(f.Text) == "" {
		return time.Time{}, false
	}
	return parseSQLTimestamp(f.Text)
}

func parseSQLTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999-07",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts.UTC(), true
		}
	}
	return time.Time{}, false
}

func parseRowInt(row map[string]sqlField, key string, fallback int) int {
	f, ok := row[key]
	if !ok || !f.Valid {
		return fallback
	}
	v, err := strconv.Atoi(strings.TrimSpace(f.Text))
	if err != nil {
		return fallback
	}
	return v
}

func decodeSourceUser(row map[string]sqlField) (SourceUser, bool) {
	id, ok := parseRowUUID(row, "user_id")
	if !ok {
		return SourceUser{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	_, deleted := parseRowTime(row, "deleted_at")
	return SourceUser{
		ID:          id,
		Username:    rowTextOr(row, "username", ""),
		DisplayName: rowTextOr(row, "display_name", ""),
		RawPassword: rowTextOr(row, "password", ""),
		Role:        rowTextOr(row, "role", "user"),
		Disabled:    deleted,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}, true
}

func decodeSourceTeam(row map[string]sqlField) (SourceTeam, bool) {
	id, ok := parseRowUUID(row, "team_id")
	if !ok {
		return SourceTeam{}, false
	}
	if _, deleted := parseRowTime(row, "deleted_at"); deleted {
		return SourceTeam{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	return SourceTeam{
		ID:         id,
		Name:       rowTextOr(row, "name", ""),
		AccessCode: rowTextOr(row, "access_code", ""),
		CreatedAt:  createdAt,
		UpdatedAt:  updatedAt,
	}, true
}

func decodeSourceTeamMember(row map[string]sqlField) (SourceTeamMember, bool) {
	id, ok := parseRowUUID(row, "id")
	if !ok {
		id, ok = parseRowUUID(row, "team_user_id")
		if !ok {
			return SourceTeamMember{}, false
		}
	}
	teamID, ok := parseRowUUID(row, "team_id")
	if !ok {
		return SourceTeamMember{}, false
	}
	userID, ok := parseRowUUID(row, "user_id")
	if !ok {
		return SourceTeamMember{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	return SourceTeamMember{
		ID:        id,
		TeamID:    teamID,
		UserID:    userID,
		Role:      rowTextOr(row, "role", "team-member"),
		CreatedAt: createdAt,
	}, true
}

func decodeSourceWebsite(row map[string]sqlField) (SourceWebsite, bool) {
	id, ok := parseRowUUID(row, "website_id")
	if !ok {
		return SourceWebsite{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	w := SourceWebsite{
		ID:        id,
		Name:      rowTextOr(row, "name", ""),
		Domain:    rowTextOr(row, "domain", ""),
		ShareID:   rowTextOr(row, "share_id", ""),
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}
	if uid, ok := parseRowUUID(row, "user_id"); ok {
		w.UserID = &uid
	}
	if tid, ok := parseRowUUID(row, "team_id"); ok {
		w.TeamID = &tid
	}
	if rt, ok := parseRowTime(row, "reset_at"); ok {
		w.ResetAt = &rt
	}
	if dt, ok := parseRowTime(row, "deleted_at"); ok {
		w.DeletedAt = &dt
	}
	return w, true
}

func decodeSourceLink(row map[string]sqlField, kind string) (SourceLink, bool) {
	idCol := "link_id"
	if kind == "pixel" {
		idCol = "pixel_id"
	}
	id, ok := parseRowUUID(row, idCol)
	if !ok {
		id, ok = parseRowUUID(row, "id")
		if !ok {
			return SourceLink{}, false
		}
	}
	if _, deleted := parseRowTime(row, "deleted_at"); deleted {
		return SourceLink{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	item := SourceLink{
		ID:        id,
		Kind:      kind,
		Name:      rowTextOr(row, "name", ""),
		Slug:      rowTextOr(row, "slug", ""),
		TargetURL: rowTextOr(row, "url", ""),
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}
	if sid, ok := parseRowUUID(row, "website_id"); ok {
		item.WebsiteID = &sid
	}
	if uid, ok := parseRowUUID(row, "user_id"); ok {
		item.UserID = &uid
	}
	return item, true
}

func decodeSourceSegment(row map[string]sqlField) (SourceSegment, bool) {
	id, ok := parseRowUUID(row, "segment_id")
	if !ok {
		id, ok = parseRowUUID(row, "id")
		if !ok {
			return SourceSegment{}, false
		}
	}
	siteID, ok := parseRowUUID(row, "website_id")
	if !ok {
		return SourceSegment{}, false
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	rawParams := rowTextOr(row, "parameters", "")
	if rawParams == "" {
		rawParams = rowTextOr(row, "value", "{}")
	}
	return SourceSegment{
		ID:         id,
		WebsiteID:  siteID,
		Kind:       rowTextOr(row, "type", "segment"),
		Name:       rowTextOr(row, "name", ""),
		Parameters: normalizeSegmentParametersJSON(rawParams),
		CreatedAt:  createdAt,
		UpdatedAt:  updatedAt,
	}, true
}

func decodeSourceBoard(row map[string]sqlField) (SourceBoard, bool) {
	id, ok := parseRowUUID(row, "board_id")
	if !ok {
		id, ok = parseRowUUID(row, "id")
		if !ok {
			return SourceBoard{}, false
		}
	}
	createdAt, ok := parseRowTime(row, "created_at")
	if !ok {
		createdAt = time.Now().UTC()
	}
	updatedAt, ok := parseRowTime(row, "updated_at")
	if !ok {
		updatedAt = createdAt
	}
	rawParams := rowTextOr(row, "parameters", "")
	if rawParams == "" {
		rawParams = rowTextOr(row, "options", "[]")
	}
	b := SourceBoard{
		ID:          id,
		Name:        rowTextOr(row, "name", ""),
		Description: rowTextOr(row, "description", ""),
		Widgets:     normalizeBoardWidgetsJSON(rawParams),
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}
	if sid, ok := parseRowUUID(row, "website_id"); ok {
		b.WebsiteID = &sid
	}
	if uid, ok := parseRowUUID(row, "user_id"); ok {
		b.UserID = &uid
	}
	return b, true
}

func decodeCompactSession(row map[string]sqlField) (uuid.UUID, compactSession, bool) {
	id, ok := parseRowUUID(row, "session_id")
	if !ok {
		return uuid.Nil, compactSession{}, false
	}
	region := rowTextOr(row, "region", "")
	if region == "" {
		region = rowTextOr(row, "subdivision1", "")
	}
	return id, compactSession{
		Hostname: rowTextOr(row, "hostname", ""),
		Browser:  rowTextOr(row, "browser", ""),
		OS:       rowTextOr(row, "os", ""),
		Device:   rowTextOr(row, "device", ""),
		Screen:   rowTextOr(row, "screen", ""),
		Language: rowTextOr(row, "language", ""),
		Country:  rowTextOr(row, "country", ""),
		Region:   region,
		City:     rowTextOr(row, "city", ""),
	}, true
}

func accumulateEventDataRow(row map[string]sqlField, grouped map[uuid.UUID]map[string]any) {
	evID, ok := parseRowUUID(row, "website_event_id")
	if !ok {
		return
	}
	key := rowTextOr(row, "data_key", "")
	if key == "" {
		return
	}
	m, exists := grouped[evID]
	if !exists {
		m = make(map[string]any)
		grouped[evID] = m
	}
	dataType := parseRowInt(row, "data_type", 1)
	if dataType == 2 {
		if numF, ok := row["number_value"]; ok && numF.Valid {
			if f, err := strconv.ParseFloat(strings.TrimSpace(numF.Text), 64); err == nil {
				m[key] = f
				return
			}
		}
	}
	if dataType == 4 {
		if dt, ok := parseRowTime(row, "date_value"); ok {
			m[key] = dt.Format(time.RFC3339)
			return
		}
	}
	if strF, ok := row["string_value"]; ok && strF.Valid {
		m[key] = strF.Text
		return
	}
	if numF, ok := row["number_value"]; ok && numF.Valid {
		if f, err := strconv.ParseFloat(strings.TrimSpace(numF.Text), 64); err == nil {
			m[key] = f
		}
	}
}

func uuidSliceToSet(ids []uuid.UUID) map[uuid.UUID]bool {
	if len(ids) == 0 {
		return nil
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

func matchEventFilter(siteID uuid.UUID, createdAt time.Time, siteFilter map[uuid.UUID]bool, since, until *time.Time) bool {
	if len(siteFilter) > 0 && !siteFilter[siteID] {
		return false
	}
	if since != nil && createdAt.Before(since.UTC()) {
		return false
	}
	if until != nil && createdAt.After(until.UTC()) {
		return false
	}
	return true
}
