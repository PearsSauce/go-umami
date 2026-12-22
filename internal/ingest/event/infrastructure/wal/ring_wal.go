package wal

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	eventdomain "umami-go/internal/ingest/event/domain"
)

const (
	// DefaultMaxBytes 对应评估总报告定型的 512 MiB 本地环形 WAL 上限（1,000 万日 PV 可缓冲约 40 分钟）。
	DefaultMaxBytes int64 = 512 << 20
	frameHeaderSize       = 8 // 4B length + 4B CRC32-IEEE
)

var ErrLocked = errors.New("wal already in use")

// Options 控制整批写入后是否在请求返回前同步到磁盘，默认沿用操作系统写回。
type Options struct {
	SyncOnAppend bool
}

// 多条事件仅在首帧声明批长。该字段受原有 CRC 保护，旧单帧缺省为独立事件。
type diskEvent struct {
	eventdomain.NormalizedEvent
	BatchSize int `json:"wal_batch_size,omitempty"`
}

type walFile interface {
	io.ReadWriteSeeker
	io.Closer
	Stat() (os.FileInfo, error)
	Truncate(int64) error
	Sync() error
}

type walEntry struct {
	seq   uint64
	event eventdomain.NormalizedEvent
	bytes int64
}

// RingWAL 实现本地磁盘持久化缓冲，隔离 HTTP 采集入口与数据库写入（规范 §4.3）。
// 只有整批写完才发布到队列。压缩前重启可能重放已落库事件，必须保留事件 ID 供写库去重。
type RingWAL struct {
	rejected   atomic.Uint64
	mu         sync.Mutex
	file       walFile
	lock       *os.File
	path       string
	opts       Options
	writeErr   error
	tail       int64 // 文件包含尚未压缩掉的已确认帧，物理尾偏移与 usedBytes 不同。
	maxBytes   int64
	usedBytes  int64
	queue      []walEntry
	nextSeq    uint64
	inFlight   int
	ticket     uint64
	compacting chan struct{}
}

// Open 打开或创建本地环形 WAL 文件，并恢复上次退出时尚未消费的合法帧。
func Open(path string, maxBytes int64) (*RingWAL, error) {
	return OpenWithOptions(path, maxBytes, Options{})
}

func OpenWithOptions(path string, maxBytes int64, opts Options) (*RingWAL, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir wal dir: %w", err)
	}
	// 压缩会替换数据文件。锁文件始终保留同一 inode，关闭时只释放句柄。
	lock, err := lockWAL(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("lock wal %s: %w", path, err)
	}
	f, err := openDataFile(path, false)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open wal file: %w", err), lock.Close())
	}
	w := &RingWAL{
		file:     f,
		lock:     lock,
		path:     path,
		opts:     opts,
		maxBytes: maxBytes,
	}
	if err := w.recover(); err != nil {
		return nil, errors.Join(err, w.Close())
	}
	if opts.SyncOnAppend {
		if err := syncWALDir(path); err != nil {
			return nil, errors.Join(err, w.Close())
		}
	}
	return w, nil
}

func (w *RingWAL) recover() error {
	info, err := w.file.Stat()
	if err != nil {
		return fmt.Errorf("stat wal: %w", err)
	}
	// 仅在文件大小证实尾帧或尾批未写完时裁剪。完整帧损坏或读盘失败必须保留现场。
	var offset int64
	var remaining, committed int
	header := make([]byte, frameHeaderSize)
	for info.Size()-offset >= frameHeaderSize {
		if _, err := io.ReadFull(w.file, header); err != nil {
			return fmt.Errorf("read wal header at %d: %w", offset, err)
		}
		payloadLen := int64(binary.BigEndian.Uint32(header[:4]))
		expectedCRC := binary.BigEndian.Uint32(header[4:8])
		if payloadLen == 0 || payloadLen > w.maxBytes {
			return fmt.Errorf("invalid wal frame length %d at %d", payloadLen, offset)
		}
		frameBytes := frameHeaderSize + payloadLen
		if frameBytes > info.Size()-offset {
			break
		}
		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(w.file, payload); err != nil {
			return fmt.Errorf("read wal payload at %d: %w", offset, err)
		}
		if crc32.ChecksumIEEE(payload) != expectedCRC {
			return fmt.Errorf("wal checksum mismatch at %d", offset)
		}
		var ev diskEvent
		if err := json.Unmarshal(payload, &ev); err != nil {
			return fmt.Errorf("decode wal frame at %d: %w", offset, err)
		}
		if ev.BatchSize != 0 {
			if remaining != 0 || ev.BatchSize < 2 {
				return fmt.Errorf("invalid wal batch at %d", offset)
			}
			remaining = ev.BatchSize
		}
		w.queue = append(w.queue, walEntry{seq: uint64(len(w.queue)), event: ev.NormalizedEvent, bytes: frameBytes})
		offset += frameBytes
		if remaining > 0 {
			remaining--
		}
		if remaining == 0 {
			w.tail, committed = offset, len(w.queue)
		}
	}
	if info.Size() != w.tail {
		if err := w.restoreTail(); err != nil {
			return err
		}
		clear(w.queue[committed:])
		w.queue = w.queue[:committed]
	}
	w.usedBytes, w.nextSeq = w.tail, uint64(committed)
	return nil
}

// 失败批次可能已写入任意长度的前缀，必须同时回退文件长度和下一次写入位置。
func (w *RingWAL) restoreTail() error {
	if err := w.file.Truncate(w.tail); err != nil {
		return fmt.Errorf("truncate wal to %d: %w", w.tail, err)
	}
	if _, err := w.file.Seek(w.tail, io.SeekStart); err != nil {
		return fmt.Errorf("seek wal to %d: %w", w.tail, err)
	}
	if w.opts.SyncOnAppend {
		if err := w.file.Sync(); err != nil {
			return fmt.Errorf("sync wal rollback: %w", err)
		}
	}
	return nil
}

func (w *RingWAL) rollbackAppend(cause error) error {
	if err := w.restoreTail(); err != nil {
		// 继续写会把成功事件追加到残帧之后，使后续恢复无法定位其边界。
		w.writeErr = fmt.Errorf("wal append disabled until reopen: %w", err)
		slog.Error("ingest WAL rollback failed, appends disabled until reopen", "append_error", cause, "rollback_error", err)
		return errors.Join(cause, w.writeErr)
	}
	return cause
}

// Append 将一批规范化事件追加到 WAL 文件与内存消费队列；超出 maxBytes 时拒绝写入。
func (w *RingWAL) Append(events ...eventdomain.NormalizedEvent) (err error) {
	defer func() {
		if err != nil {
			w.rejected.Add(uint64(len(events)))
		}
	}()
	if len(events) == 0 {
		return nil
	}
	frames := make([][]byte, 0, len(events))
	var addBytes int64
	for i, ev := range events {
		var size int
		if i == 0 && len(events) > 1 {
			size = len(events)
		}
		frame, err := encodeFrame(ev, size)
		if err != nil {
			return err
		}
		frames = append(frames, frame)
		addBytes += int64(len(frame))
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return os.ErrClosed
	}
	if w.writeErr != nil {
		return w.writeErr
	}
	if addBytes > w.maxBytes-w.usedBytes {
		return eventdomain.ErrWALFull
	}

	for _, frame := range frames {
		if err := writeFrame(w.file, frame); err != nil {
			return w.rollbackAppend(err)
		}
	}
	if w.opts.SyncOnAppend {
		if err := w.file.Sync(); err != nil {
			return w.rollbackAppend(fmt.Errorf("sync wal batch: %w", err))
		}
	}
	for i, frame := range frames {
		w.queue = append(w.queue, walEntry{seq: w.nextSeq, event: events[i], bytes: int64(len(frame))})
		w.nextSeq++
	}
	w.tail += addBytes
	w.usedBytes += addBytes
	return nil
}

// DequeueBatch 取出最多 max 条待落库事件，并在调用方确认落库后通过 ack 释放缓冲。
// 同一时刻仅允许一组在途批次，避免乱序 ack 造成未落库帧被误截断。
func (w *RingWAL) DequeueBatch(max int) ([]eventdomain.NormalizedEvent, func() error, error) {
	if max <= 0 {
		max = 500
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.inFlight > 0 || len(w.queue) == 0 {
		return nil, func() error { return nil }, nil
	}

	n := len(w.queue)
	if n > max {
		n = max
	}
	out := make([]eventdomain.NormalizedEvent, n)
	for i := 0; i < n; i++ {
		out[i] = w.queue[i].event
	}
	w.inFlight = n
	w.ticket++
	ticket := w.ticket

	acked := false
	ack := func() error {
		w.mu.Lock()
		// 已释放的批次不能确认后一次重试，即使两批条数恰好相同。
		if acked || w.ticket != ticket || w.inFlight == 0 {
			w.mu.Unlock()
			return nil
		}
		acked = true
		var freed int64
		for i := 0; i < n && i < len(w.queue); i++ {
			freed += w.queue[i].bytes
		}
		w.queue = append([]walEntry(nil), w.queue[n:]...)
		w.usedBytes -= freed
		if w.usedBytes < 0 {
			w.usedBytes = 0
		}
		w.inFlight = 0
		if len(w.queue) == 0 {
			err := w.truncateDrainedLocked()
			w.mu.Unlock()
			return err
		}
		if w.compacting != nil || w.file == nil || w.writeErr != nil || w.tail <= w.maxBytes/2 {
			w.mu.Unlock()
			return nil
		}
		snapshot := append([]walEntry(nil), w.queue...)
		w.compacting = make(chan struct{})
		w.mu.Unlock()

		return w.compactUnlocked(snapshot)
	}

	return out, ack, nil
}

// ReleaseInFlight 在批刷事务失败回滚后解除在途锁定，待下一轮重试落库。
func (w *RingWAL) ReleaseInFlight() {
	w.mu.Lock()
	w.inFlight = 0
	w.mu.Unlock()
}

func (w *RingWAL) truncateDrainedLocked() error {
	if w.file == nil || w.writeErr != nil {
		return nil
	}
	if err := w.file.Truncate(0); err != nil {
		return fmt.Errorf("truncate drained wal: %w", err)
	}
	w.tail = 0
	if _, err := w.file.Seek(0, io.SeekStart); err != nil {
		w.writeErr = fmt.Errorf("rewind drained wal: %w", err)
		return w.writeErr
	}
	w.usedBytes = 0
	return nil
}

// compactUnlocked 在锁外完成快照帧编码、写盘与 fsync，仅在尾部增量补写与原子切换句柄时短持互斥锁，
// 防止大队列压缩阻塞高吞吐 /api/send 热路径。
func (w *RingWAL) compactUnlocked(snapshot []walEntry) (err error) {
	defer func() {
		w.mu.Lock()
		close(w.compacting)
		w.compacting = nil
		w.mu.Unlock()
	}()

	tmpPath := w.path + ".compact"
	tmp, err := openDataFile(tmpPath, true)
	if err != nil {
		return fmt.Errorf("open compact wal: %w", err)
	}
	defer func() {
		if tmp != nil {
			err = errors.Join(err, tmp.Close(), os.Remove(tmpPath))
		}
	}()
	newUsed, err := writeSnapshot(tmp, snapshot)
	if err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	// 压缩期间若另一次确认已推进队首，旧快照会复活已确认记录，本轮放弃切换。
	if w.file == nil || w.writeErr != nil || len(w.queue) == 0 || w.queue[0].seq != snapshot[0].seq {
		return nil
	}
	// 切换成功前不修改现有队列的字节计数。压缩窗口内追加的完整批次随快照一起发布。
	delta := append([]walEntry(nil), w.queue[len(snapshot):]...)
	if len(delta) > 0 {
		n, err := writeSnapshot(tmp, delta)
		if err != nil {
			return err
		}
		newUsed += n
		if err := tmp.Sync(); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpPath, w.path); err != nil {
		return err
	}
	oldFile := w.file
	w.file, tmp = tmp, nil
	copy(w.queue, snapshot)
	copy(w.queue[len(snapshot):], delta)
	w.tail, w.usedBytes = newUsed, newUsed
	if w.opts.SyncOnAppend {
		if err := syncWALDir(w.path); err != nil {
			w.writeErr = fmt.Errorf("sync compact wal directory: %w", err)
		}
	}
	return errors.Join(w.writeErr, oldFile.Close())
}

// 压缩文件整体原子替换，已确认前缀可以落在请求中间，剩余帧无需保留原批长。
func writeSnapshot(dst io.Writer, entries []walEntry) (int64, error) {
	var total int64
	for i := range entries {
		frame, err := encodeFrame(entries[i].event, 0)
		if err != nil {
			return 0, err
		}
		if err := writeFrame(dst, frame); err != nil {
			return 0, err
		}
		entries[i].bytes = int64(len(frame))
		total += entries[i].bytes
	}
	return total, nil
}

func writeFrame(dst io.Writer, frame []byte) error {
	n, err := dst.Write(frame)
	if err != nil {
		return fmt.Errorf("write wal frame: %w", err)
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	return nil
}

func encodeFrame(ev eventdomain.NormalizedEvent, batchSize int) ([]byte, error) {
	payload, err := json.Marshal(diskEvent{NormalizedEvent: ev, BatchSize: batchSize})
	if err != nil {
		return nil, fmt.Errorf("marshal wal event: %w", err)
	}
	frame := make([]byte, frameHeaderSize+len(payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(frame[4:8], crc32.ChecksumIEEE(payload))
	copy(frame[frameHeaderSize:], payload)
	return frame, nil
}

func (w *RingWAL) PendingCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.queue)
}

func (w *RingWAL) Close() error {
	w.mu.Lock()
	if w.file == nil {
		w.mu.Unlock()
		return nil
	}
	file, lock, compacting := w.file, w.lock, w.compacting
	w.file = nil
	w.mu.Unlock()
	// 旧压缩任务结束前不得释放路径锁，否则新实例会和旧实例同时操作同一临时文件。
	if compacting != nil {
		<-compacting
	}
	return errors.Join(file.Close(), lock.Close())
}

// Stats 只读取已提交到队列的状态。旧帧没有接收时间，按事件时间估算等待时长。
func (w *RingWAL) Stats() (pending int, used, capacity int64, oldest time.Time, rejected uint64, stopped bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) > 0 {
		oldest = w.queue[0].event.ReceivedAt
		if oldest.IsZero() {
			oldest = w.queue[0].event.CreatedAt
		}
	}
	return len(w.queue), w.usedBytes, w.maxBytes, oldest, w.rejected.Load(), w.file == nil || w.writeErr != nil
}
