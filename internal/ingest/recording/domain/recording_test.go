package domain_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"umami-go/internal/ingest/recording/domain"
)

func TestPackWebsiteChunksPerSiteIsolationAndRangeIntegrity(t *testing.T) {
	siteA := uuid.New()
	siteB := uuid.New()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	key := domain.ReplayPackObjectKey(siteA, now, uuid.New())
	if !strings.HasPrefix(key, "replays/raw/"+siteA.String()+"/2026-03-08/") {
		t.Fatalf("unexpected object key format: %s", key)
	}

	// 严禁跨站混包。
	if _, _, err := domain.PackWebsiteChunks(siteA, key, []domain.ReplayEnvelope{
		{WebsiteID: siteB, SessionID: uuid.New(), RawEvents: json.RawMessage(`[]`)},
	}, now); err == nil {
		t.Fatal("expected error when packing cross-website replay chunks")
	}

	payload1 := json.RawMessage(`[{"type":4,"timestamp":1000,"data":{"width":1280,"height":720}}]`)
	payload2 := json.RawMessage(`[{"type":3,"timestamp":1500,"data":{"source":1}}]`)
	packBytes, indices, err := domain.PackWebsiteChunks(siteA, key, []domain.ReplayEnvelope{
		{WebsiteID: siteA, SessionID: uuid.New(), ChunkIndex: 0, EntryURL: "/pricing?ref=gh", EventCount: 1, StartedAt: now, EndedAt: now.Add(time.Second), RawEvents: payload1},
		{WebsiteID: siteA, SessionID: uuid.New(), ChunkIndex: 1, EntryURL: "/pricing", EventCount: 1, StartedAt: now.Add(time.Second), EndedAt: now.Add(2 * time.Second), RawEvents: payload2},
	}, now)
	if err != nil || len(indices) != 2 {
		t.Fatalf("pack failed: indices=%d err=%v", len(indices), err)
	}

	// 按索引区间直接切片即可独立 gzip 解压还原原始分片（验证零解压 Range 透传前提）。
	for i, want := range []string{string(payload1), string(payload2)} {
		idx := indices[i]
		if idx.ID.Version() != 7 {
			t.Fatalf("chunk %d expected UUID v7 index ID, got v%d (%s)", i, idx.ID.Version(), idx.ID)
		}
		slice := packBytes[idx.ByteOffset : idx.ByteOffset+idx.ByteLength]
		gz, err := gzip.NewReader(bytes.NewReader(slice))
		if err != nil {
			t.Fatalf("chunk %d gzip reader: %v", i, err)
		}
		plain, err := io.ReadAll(gz)
		_ = gz.Close()
		if err != nil {
			t.Fatalf("chunk %d read: %v", i, err)
		}
		if string(plain) != want {
			t.Fatalf("chunk %d mismatch: got=%s want=%s", i, string(plain), want)
		}
	}
}
