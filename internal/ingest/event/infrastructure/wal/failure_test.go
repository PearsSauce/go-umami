package wal

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	eventdomain "umami-go/internal/ingest/event/domain"
)

func walSample(path string) eventdomain.NormalizedEvent {
	return eventdomain.NormalizedEvent{
		EventID: uuid.New(), WebsiteID: uuid.New(), CreatedAt: time.Now().UTC(), URLPath: path,
	}
}

func openTestWAL(t *testing.T, path string, syncOnAppend bool) *RingWAL {
	t.Helper()
	w, err := OpenWithOptions(path, 0, Options{SyncOnAppend: syncOnAppend})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func walBytes(t *testing.T, path string) []byte {
	t.Helper()
	buf, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return buf
}

func checkPending(t *testing.T, w *RingWAL, want ...eventdomain.NormalizedEvent) {
	t.Helper()
	batch, _, err := w.DequeueBatch(len(want) + 1)
	if err != nil || len(batch) != len(want) {
		t.Fatalf("pending %d, want %d, err=%v", len(batch), len(want), err)
	}
	for i, ev := range batch {
		if ev.EventID != want[i].EventID || ev.URLPath != want[i].URLPath {
			t.Fatalf("event %d: got %s, want %s", i, ev.EventID, want[i].EventID)
		}
	}
	w.ReleaseInFlight()
}

// 以真实文件为底层，只在指定的帧、同步或回退处注入失败。
type faultFile struct {
	walFile
	writes, syncs, reads           int
	failWrite, failSync, failRead  int
	writeErr, truncateErr, seekErr error
	abort                          bool
}

func (f *faultFile) Write(p []byte) (int, error) {
	f.writes++
	if f.writes != f.failWrite {
		return f.walFile.Write(p)
	}
	n, err := f.walFile.Write(p[:4])
	if err != nil {
		return n, err
	}
	if f.abort {
		// 模拟进程在写完两帧和第三帧头的一半后退出，绕过回退与正常关闭。
		os.Exit(23)
	}
	return n, f.writeErr
}

func (f *faultFile) Sync() error {
	f.syncs++
	if f.syncs == f.failSync {
		return io.ErrClosedPipe
	}
	return f.walFile.Sync()
}

func (f *faultFile) Truncate(size int64) error {
	if f.truncateErr != nil {
		return f.truncateErr
	}
	return f.walFile.Truncate(size)
}

func (f *faultFile) Seek(offset int64, whence int) (int64, error) {
	if f.seekErr != nil {
		return 0, f.seekErr
	}
	return f.walFile.Seek(offset, whence)
}

func (f *faultFile) Read(p []byte) (int, error) {
	f.reads++
	if f.reads == f.failRead {
		return 0, io.ErrUnexpectedEOF
	}
	return f.walFile.Read(p)
}

func TestAppendRollsBackWholeBatch(t *testing.T) {
	for _, tc := range []struct {
		name                string
		failWrite, failSync int
		writeErr, want      error
	}{
		{"short-write", 3, 0, nil, io.ErrShortWrite},
		{"disk-full", 3, 0, syscall.ENOSPC, syscall.ENOSPC},
		{"partial-error", 3, 0, io.ErrClosedPipe, io.ErrClosedPipe},
		{"sync", 0, 1, nil, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "lane.wal")
			w := openTestWAL(t, path, tc.failSync != 0)
			first, later := walSample("/existing"), walSample("/later")
			if err := w.Append(first); err != nil {
				t.Fatal(err)
			}
			before := walBytes(t, path)
			f := &faultFile{walFile: w.file, failWrite: tc.failWrite, failSync: tc.failSync, writeErr: tc.writeErr}
			w.file = f
			batch := []eventdomain.NormalizedEvent{walSample("/a"), walSample("/b"), walSample("/c")}
			if err := w.Append(batch...); !errors.Is(err, tc.want) {
				t.Fatalf("append error %v, want %v", err, tc.want)
			}
			checkPending(t, w, first)
			if !bytes.Equal(before, walBytes(t, path)) || w.nextSeq != 1 || w.usedBytes != int64(len(before)) || w.tail != w.usedBytes {
				t.Fatal("failed append changed file or queue accounting")
			}
			if err := w.Append(later); err != nil {
				t.Fatal(err)
			}
			if err := w.Append(batch...); err != nil {
				t.Fatal(err)
			}
			if tc.failSync == 0 && f.syncs != 0 || tc.failSync == 1 && f.syncs != 4 {
				t.Fatalf("unexpected sync count %d", f.syncs)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			checkPending(t, openTestWAL(t, path, false), append([]eventdomain.NormalizedEvent{first, later}, batch...)...)
		})
	}
}

func TestRollbackFailureDisablesAppend(t *testing.T) {
	for _, step := range []string{"truncate", "seek", "sync"} {
		t.Run(step, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "lane.wal")
			w := openTestWAL(t, path, true)
			f := &faultFile{walFile: w.file, failWrite: 3}
			switch step {
			case "truncate":
				f.truncateErr = io.ErrClosedPipe
			case "seek":
				f.seekErr = io.ErrClosedPipe
			case "sync":
				f.failSync = 1
			}
			w.file = f
			if err := w.Append(walSample("/a"), walSample("/b"), walSample("/c")); !errors.Is(err, io.ErrShortWrite) || !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("rollback failure missing: %v", err)
			}
			if err := w.Append(walSample("/reject")); !errors.Is(err, io.ErrClosedPipe) || f.writes != 3 || w.PendingCount() != 0 {
				t.Fatalf("wal accepted writes after failed rollback: %v", err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			checkPending(t, openTestWAL(t, path, true))
		})
	}
}

func TestWALInterruptedBatchWithLegacyPrefix(t *testing.T) {
	if path := os.Getenv("UMAMI_TEST_CRASH_WAL"); path != "" {
		w := openTestWAL(t, path, false)
		w.file = &faultFile{walFile: w.file, failWrite: 3, abort: true}
		t.Fatalf("unexpected append return %v", w.Append(walSample("/a"), walSample("/b"), walSample("/c")))
	}
	legacy := walSample("/legacy")
	payload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	frame = binary.BigEndian.AppendUint32(frame, crc32.ChecksumIEEE(payload))
	frame = append(frame, payload...)
	path := filepath.Join(t.TempDir(), "lane.wal")
	if err := os.WriteFile(path, frame, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWALInterruptedBatchWithLegacyPrefix$")
	cmd.Env = append(os.Environ(), "UMAMI_TEST_CRASH_WAL="+path)
	var exit *exec.ExitError
	if out, err := cmd.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("unexpected process result %v: %s", err, out)
	}
	torn := walBytes(t, path)
	if len(torn) <= len(frame)+4 {
		t.Fatal("no interrupted batch written")
	}
	// 首帧标记须覆盖恰好在两帧之间退出的情况，不能仅依赖尾帧 CRC。
	for _, size := range []int{len(torn), len(torn) - 4, len(torn) - 5} {
		if err := os.WriteFile(path, torn[:size], 0o600); err != nil {
			t.Fatal(err)
		}
		w := openTestWAL(t, path, true)
		checkPending(t, w, legacy)
		if !bytes.Equal(walBytes(t, path), frame) {
			t.Fatal("incomplete batch retained or legacy prefix lost")
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryPreservesCorruptOrUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lane.wal")
	w := openTestWAL(t, path, false)
	for _, name := range []string{"/one", "/two", "/three"} {
		if err := w.Append(walSample(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	good := walBytes(t, path)
	f, err := openDataFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	reader := &RingWAL{file: &faultFile{walFile: f, failRead: 4}, maxBytes: DefaultMaxBytes}
	err = reader.recover()
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(good, walBytes(t, path)) {
		t.Fatalf("payload read failure lost original data: %v", err)
	}
	bad := slices.Clone(good)
	bad[frameHeaderSize+int(binary.BigEndian.Uint32(bad[:4]))+frameHeaderSize] ^= 1
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(path, 0); err == nil {
		_ = opened.Close()
		t.Fatal("checksum error ignored")
	}
	if !bytes.Equal(bad, walBytes(t, path)) {
		t.Fatal("damaged file was truncated")
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := openTestWAL(t, path, false); w.PendingCount() != 3 {
		t.Fatal("missing frames after file restored")
	}
}

func TestExclusiveLockSurvivesCompaction(t *testing.T) {
	if path := os.Getenv("UMAMI_TEST_LOCK_WAL"); path != "" {
		if other, err := Open(path, 0); !errors.Is(err, ErrLocked) {
			if other != nil {
				_ = other.Close()
			}
			t.Fatalf("child process opened a busy wal: %v", err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "lane.wal")
	w := openTestWAL(t, path, true)
	if other, err := Open(path, 0); !errors.Is(err, ErrLocked) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("second open: %v", err)
	}
	a, b, c, d := walSample("/a"), walSample("/b"), walSample("/c"), walSample("/d")
	if err := w.Append(a, b, c); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	w.maxBytes = w.usedBytes
	if err := w.Append(d); !errors.Is(err, eventdomain.ErrWALFull) {
		t.Fatalf("expected full wal: %v", err)
	}
	_, stale, err := w.DequeueBatch(1)
	if err != nil {
		t.Fatal(err)
	}
	w.ReleaseInFlight()
	_, ack, err := w.DequeueBatch(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := stale(); err != nil || w.PendingCount() != 3 {
		t.Fatalf("stale ack removed current retry: %v", err)
	}
	if err := ack(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || w.tail != after.Size() || w.usedBytes != w.tail {
		t.Fatal("compaction did not replace file and update accounting")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestExclusiveLockSurvivesCompaction$")
	cmd.Env = append(os.Environ(), "UMAMI_TEST_LOCK_WAL="+path, "GORACE=atexit_sleep_ms=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lock did not survive file replacement: %v %s", err, out)
	}
	if err := w.Append(d); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	checkPending(t, openTestWAL(t, path, false), b, c, d)
}
