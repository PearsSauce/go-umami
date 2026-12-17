package wal

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"

	eventdomain "umami-go/internal/ingest/event/domain"
)

const (
	// DefaultMaxBytes 对应评估总报告定型的 512 MiB 本地环形 WAL 上限（1,000 万日 PV 可缓冲约 40 分钟）。
	DefaultMaxBytes int64 = 512 << 20
	frameHeaderSize       = 8 // 4B length + 4B CRC32-IEEE
)

type walEntry struct {
	seq   uint64
	event eventdomain.NormalizedEvent
	bytes int64
}

// RingWAL 实现本地磁盘持久化缓冲，隔离 HTTP 采集入口与数据库写入（规范 §4.3）。
// 帧格式为 [uint32 len][uint32 crc32][json payload]；当未消费队列清空时自动截断文件回零，
// 重启时按 CRC 校验逐帧重放恢复未落库事件，超容量上限返回 ErrWALFull 防打爆宿主机磁盘。
type RingWAL struct {
	mu         sync.Mutex
	file       *os.File
	path       string
	maxBytes   int64
	usedBytes  int64
	queue      []walEntry
	headSeq    uint64
	nextSeq    uint64
	inFlight   int
	compacting bool
}

// Open 打开或创建本地环形 WAL 文件，并恢复上次退出时尚未消费的合法帧。
func Open(path string, maxBytes int64) (*RingWAL, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir wal dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open wal file: %w", err)
	}
	w := &RingWAL{
		file:     f,
		path:     path,
		maxBytes: maxBytes,
	}
	if err := w.recover(); err != nil {
		_ = f.Close()
		return nil, err
	}
	return w, nil
}

func (w *RingWAL) recover() error {
	if _, err := w.file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek wal start: %w", err)
	}
	var validOffset int64
	header := make([]byte, frameHeaderSize)

	for {
		_, err := io.ReadFull(w.file, header)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read wal header: %w", err)
		}
		payloadLen := binary.BigEndian.Uint32(header[:4])
		expectedCRC := binary.BigEndian.Uint32(header[4:8])
		if payloadLen == 0 || int64(payloadLen) > w.maxBytes {
			break
		}
		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(w.file, payload); err != nil {
			break
		}
		if crc32.ChecksumIEEE(payload) != expectedCRC {
			// 尾部半写或损坏帧截断丢弃，保留此前已完整落盘的全部帧。
			break
		}
		var ev eventdomain.NormalizedEvent
		if err := json.Unmarshal(payload, &ev); err != nil {
			break
		}
		frameBytes := int64(frameHeaderSize) + int64(payloadLen)
		w.queue = append(w.queue, walEntry{seq: w.nextSeq, event: ev, bytes: frameBytes})
		w.nextSeq++
		w.usedBytes += frameBytes
		validOffset += frameBytes
	}

	if err := w.file.Truncate(validOffset); err != nil {
		return fmt.Errorf("truncate wal tail: %w", err)
	}
	if _, err := w.file.Seek(validOffset, io.SeekStart); err != nil {
		return fmt.Errorf("seek wal tail: %w", err)
	}
	return nil
}

// Append 将一批规范化事件追加到 WAL 文件与内存消费队列；超出 maxBytes 时拒绝写入。
func (w *RingWAL) Append(events ...eventdomain.NormalizedEvent) error {
	if len(events) == 0 {
		return nil
	}
	frames := make([][]byte, 0, len(events))
	var addBytes int64
	for _, ev := range events {
		payload, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("marshal wal event: %w", err)
		}
		frame := make([]byte, frameHeaderSize+len(payload))
		binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
		binary.BigEndian.PutUint32(frame[4:8], crc32.ChecksumIEEE(payload))
		copy(frame[frameHeaderSize:], payload)
		frames = append(frames, frame)
		addBytes += int64(len(frame))
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		return fmt.Errorf("wal closed")
	}
	if w.usedBytes+addBytes > w.maxBytes {
		return eventdomain.ErrWALFull
	}

	for i, frame := range frames {
		if _, err := w.file.Write(frame); err != nil {
			return fmt.Errorf("write wal frame: %w", err)
		}
		w.queue = append(w.queue, walEntry{seq: w.nextSeq, event: events[i], bytes: int64(len(frame))})
		w.nextSeq++
		w.usedBytes += int64(len(frame))
	}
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

	acked := false
	ack := func() error {
		w.mu.Lock()
		if acked {
			w.mu.Unlock()
			return nil
		}
		acked = true
		var freed int64
		for i := 0; i < n && i < len(w.queue); i++ {
			freed += w.queue[i].bytes
		}
		w.queue = append([]walEntry(nil), w.queue[n:]...)
		w.headSeq += uint64(n)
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
		if w.compacting || w.file == nil {
			w.mu.Unlock()
			return nil
		}
		info, statErr := w.file.Stat()
		if statErr != nil || info.Size() <= w.maxBytes/2 {
			w.mu.Unlock()
			return nil
		}
		snapshot := append([]walEntry(nil), w.queue...)
		snapEndSeq := w.nextSeq
		w.compacting = true
		w.mu.Unlock()

		return w.compactUnlocked(snapshot, snapEndSeq)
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
	if w.file == nil {
		w.usedBytes = 0
		return nil
	}
	if err := w.file.Truncate(0); err != nil {
		return fmt.Errorf("truncate drained wal: %w", err)
	}
	if _, err := w.file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind drained wal: %w", err)
	}
	w.usedBytes = 0
	return nil
}

// compactUnlocked 在锁外完成快照帧编码、写盘与 fsync，仅在尾部增量补写与原子切换句柄时短持互斥锁，
// 防止大队列压缩阻塞高吞吐 /api/send 热路径。
func (w *RingWAL) compactUnlocked(snapshot []walEntry, snapEndSeq uint64) error {
	defer func() {
		w.mu.Lock()
		w.compacting = false
		w.mu.Unlock()
	}()

	tmpPath := w.path + ".compact"
	tmp, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open compact wal: %w", err)
	}
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	encodedSizes := make(map[uint64]int64, len(snapshot))
	for i := range snapshot {
		frame, mErr := encodeFrame(snapshot[i].event)
		if mErr != nil {
			cleanupTmp()
			return mErr
		}
		if _, wErr := tmp.Write(frame); wErr != nil {
			cleanupTmp()
			return wErr
		}
		encodedSizes[snapshot[i].seq] = int64(len(frame))
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.file == nil {
		cleanupTmp()
		return nil
	}
	if len(w.queue) == 0 {
		cleanupTmp()
		return w.truncateDrainedLocked()
	}

	// 将压缩窗口内并发 Append 进来的增量帧补写到新文件尾部，保证零丢帧。
	var newUsed int64
	for i := range w.queue {
		if w.queue[i].seq >= snapEndSeq {
			frame, mErr := encodeFrame(w.queue[i].event)
			if mErr != nil {
				cleanupTmp()
				return mErr
			}
			if _, wErr := tmp.Write(frame); wErr != nil {
				cleanupTmp()
				return wErr
			}
			w.queue[i].bytes = int64(len(frame))
		} else if sz, ok := encodedSizes[w.queue[i].seq]; ok {
			w.queue[i].bytes = sz
		}
		newUsed += w.queue[i].bytes
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return err
	}
	if err := os.Rename(tmpPath, w.path); err != nil {
		cleanupTmp()
		return err
	}
	oldFile := w.file
	w.file = tmp
	w.usedBytes = newUsed
	_ = oldFile.Close()
	return nil
}

func encodeFrame(ev eventdomain.NormalizedEvent) ([]byte, error) {
	payload, err := json.Marshal(ev)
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
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
