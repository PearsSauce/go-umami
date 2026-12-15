package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

const checkpointVersion = 1

// Checkpoint 记录流式事件迁移的持久化位点，支持百万至千万级事件中断后秒级续传。
type Checkpoint struct {
	Version         int       `json:"version"`
	SourceDialect   string    `json:"source_dialect"`
	CursorTime      time.Time `json:"cursor_time"`
	CursorID        uuid.UUID `json:"cursor_id"`
	DumpEventOffset int64     `json:"dump_event_offset,omitempty"`
	MigratedEvents  int64     `json:"migrated_events"`
	SkippedEvents   int64     `json:"skipped_events"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func loadCheckpoint(path string) (Checkpoint, bool, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return Checkpoint{}, false, nil
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Checkpoint{}, false, nil
		}
		return Checkpoint{}, false, fmt.Errorf("read checkpoint %s: %w", clean, err)
	}
	var cp Checkpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		return Checkpoint{}, false, fmt.Errorf("decode checkpoint %s: %w", clean, err)
	}
	if cp.Version != checkpointVersion {
		return Checkpoint{}, false, fmt.Errorf("unsupported checkpoint version %d in %s", cp.Version, clean)
	}
	return cp, true, nil
}

// saveCheckpointAtomic 使用同目录临时文件写入后原子重命名，避免进程意外中断产生半截 JSON 文件。
func saveCheckpointAtomic(path string, cp Checkpoint) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil
	}
	cp.Version = checkpointVersion
	cp.UpdatedAt = time.Now().UTC()

	dir := filepath.Dir(clean)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("mkdir checkpoint dir %s: %w", dir, err)
		}
	}
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return fmt.Errorf("encode checkpoint: %w", err)
	}
	tmpPath := clean + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("write checkpoint temp file: %w", err)
	}
	if err := os.Rename(tmpPath, clean); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename checkpoint file: %w", err)
	}
	return nil
}
