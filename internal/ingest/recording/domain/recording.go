package domain

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"umami-go/shared/common/idgen"
)

const (
	// MaxRecordPayloadBytes 泳道 2（/api/record）单次请求体硬限 1 MiB（规范 §2.1）。
	MaxRecordPayloadBytes = 1 << 20
	maxClicksPerBatch     = 200
)

var (
	ErrPayloadTooLarge = errors.New("recording: payload exceeds 1 MiB limit")
	ErrInvalidPayload  = errors.New("recording: invalid record payload")
	ErrUnknownWebsite  = errors.New("recording: unknown website")
	ErrQueueFull       = errors.New("recording: lane 2 async buffer full")
)

// ReplayEnvelope 表示单次上报的 rrweb 录屏分片（原样 JSON 载荷，经异步打包为按站 .pack 写入 BlobStore）。
type ReplayEnvelope struct {
	WebsiteID  uuid.UUID
	SessionID  uuid.UUID
	ChunkIndex int32
	EntryURL   string
	EventCount int32
	StartedAt  time.Time
	EndedAt    time.Time
	RawEvents  json.RawMessage
}

// HeatmapClick 表示热图单次点击的双策略坐标样本（全页比例 + CSS Selector 相对偏移）。
type HeatmapClick struct {
	ID        uuid.UUID
	WebsiteID uuid.UUID
	URLPath   string
	RX        float64
	RY        float64
	PageW     int32
	PageH     int32
	ViewportW int32
	ViewportH int32
	Selector  string
	ElRelX    float64
	ElRelY    float64
	CreatedAt time.Time
}

// HeatmapSnapshotEnvelope 表示低频单帧 DOM 快照（用于 sandbox="" 零脚本热图背景）。
type HeatmapSnapshotEnvelope struct {
	WebsiteID  uuid.UUID
	URLPath    string
	PageW      int32
	PageH      int32
	ViewportW  int32
	ViewportH  int32
	HTML       string
	CapturedAt time.Time
}

// PackedChunkIndex 描述写入单个按站 .pack 对象后的精确字节区间索引，供零解压 Range 回放透传。
type PackedChunkIndex struct {
	ID         uuid.UUID
	WebsiteID  uuid.UUID
	SessionID  uuid.UUID
	ChunkIndex int32
	EntryURL   string
	ObjectKey  string
	ByteOffset int64
	ByteLength int64
	EventCount int32
	Encoding   string
	StartedAt  time.Time
	EndedAt    time.Time
	CreatedAt  time.Time
}

// ReplayPackObjectKey 生成严格按 website_id 前缀隔离的 .pack 对象键（规范 §9.2），杜绝多站混包。
func ReplayPackObjectKey(websiteID uuid.UUID, day time.Time, packID uuid.UUID) string {
	return fmt.Sprintf("replays/raw/%s/%s/%s.pack", websiteID.String(), day.UTC().Format("2006-01-02"), packID.String())
}

// HeatmapSnapshotObjectKey 生成严格按 website_id 前缀隔离的热图快照对象键。
func HeatmapSnapshotObjectKey(websiteID uuid.UUID, day time.Time, snapshotID uuid.UUID) string {
	return fmt.Sprintf("heatmaps/snapshots/%s/%s/%s.html.gz", websiteID.String(), day.UTC().Format("2006-01-02"), snapshotID.String())
}

// PackWebsiteChunks 将同一站点的多个录屏分片独立 gzip 压缩并拼接为单一按站 .pack 字节流。
// 每片保留独立合法的 gzip 帧区间 [byte_offset, byte_offset+byte_length)，
// 使得回放时通过 BlobStore.GetRange 零解压直出单个分片即可被浏览器原生 Content-Encoding: gzip 解码。
func PackWebsiteChunks(websiteID uuid.UUID, objectKey string, chunks []ReplayEnvelope, now time.Time) ([]byte, []PackedChunkIndex, error) {
	var packBuf bytes.Buffer
	indices := make([]PackedChunkIndex, 0, len(chunks))

	for _, ch := range chunks {
		if ch.WebsiteID != websiteID {
			return nil, nil, fmt.Errorf("%w: cross-website pack mixing forbidden", ErrInvalidPayload)
		}
		var gzBuf bytes.Buffer
		gz := gzip.NewWriter(&gzBuf)
		if _, err := gz.Write(ch.RawEvents); err != nil {
			_ = gz.Close()
			return nil, nil, fmt.Errorf("gzip replay chunk: %w", err)
		}
		if err := gz.Close(); err != nil {
			return nil, nil, fmt.Errorf("close replay gzip: %w", err)
		}
		compressed := gzBuf.Bytes()
		offset := int64(packBuf.Len())
		packBuf.Write(compressed)

		indices = append(indices, PackedChunkIndex{
			ID:         idgen.MustNewV7(),
			WebsiteID:  ch.WebsiteID,
			SessionID:  ch.SessionID,
			ChunkIndex: ch.ChunkIndex,
			EntryURL:   NormalizeURLPath(ch.EntryURL),
			ObjectKey:  objectKey,
			ByteOffset: offset,
			ByteLength: int64(len(compressed)),
			EventCount: ch.EventCount,
			Encoding:   "gzip",
			StartedAt:  ch.StartedAt.UTC(),
			EndedAt:    ch.EndedAt.UTC(),
			CreatedAt:  now.UTC(),
		})
	}
	return packBuf.Bytes(), indices, nil
}

// CompressSnapshotHTML 将单帧热图 HTML 压缩为 gzip 字节流。
func CompressSnapshotHTML(rawHTML string) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte(rawHTML)); err != nil {
		_ = gz.Close()
		return nil, fmt.Errorf("gzip heatmap snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("close heatmap gzip: %w", err)
	}
	return buf.Bytes(), nil
}

// NormalizeURLPath 统一剥离查询串、裁剪至 500 字符并确保以 / 开头。
func NormalizeURLPath(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return "/"
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// ClampClickBatch 校验并裁剪单批热图点击样本数量与坐标范围 [0, 1]。
func ClampClickBatch(clicks []HeatmapClick) ([]HeatmapClick, error) {
	if len(clicks) == 0 || len(clicks) > maxClicksPerBatch {
		return nil, fmt.Errorf("%w: heatmap clicks batch must be 1..%d", ErrInvalidPayload, maxClicksPerBatch)
	}
	out := make([]HeatmapClick, 0, len(clicks))
	for _, c := range clicks {
		if c.PageW <= 0 || c.PageH <= 0 || c.ViewportW <= 0 || c.ViewportH <= 0 {
			continue
		}
		c.URLPath = NormalizeURLPath(c.URLPath)
		c.RX = clamp01(c.RX)
		c.RY = clamp01(c.RY)
		c.ElRelX = clamp01(c.ElRelX)
		c.ElRelY = clamp01(c.ElRelY)
		if len(c.Selector) > 300 {
			c.Selector = c.Selector[:300]
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: zero valid heatmap clicks", ErrInvalidPayload)
	}
	return out, nil
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
