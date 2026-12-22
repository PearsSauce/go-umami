package spool

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

// entry 的序号只用于确认队首。每条业务记录的 ID 由采集端生成，重放时必须原样保留。
type entry[T any] struct {
	At     time.Time
	Record T
	seq    uint64
}

// journal 每个队列独占一个文件。文件事务提交在入队成功之前、数据库写入成功之后。
// 如果两次提交之间退出，磁盘中仍有旧记录，重启后依靠业务 ID 消除重复写入。
type journal struct {
	mu     sync.Mutex // 使文件提交顺序与内存队列发布顺序一致，不能跨 PostgreSQL 事务持有。
	db     *bolt.DB
	bucket []byte
}

// Open 保留已有未确认记录。配置缩容时先消化超出容量的旧记录，期间拒绝新增。
// 目录为空时仅使用内存。启用持久化后，无法恢复的文件会阻止启动，避免静默丢弃历史。
func Open[T any](name string, capacity, batchSize int, interval time.Duration, write func(context.Context, []T) (int, error), dir string) (*Queue[T], error) {
	q := New(name, capacity, batchSize, interval, write)
	if dir == "" {
		return q, nil
	}
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return nil, errors.New("spool: invalid queue name")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create spool directory: %w", err)
	}
	db, err := bolt.Open(filepath.Join(dir, name+".db"), 0o600, &bolt.Options{Timeout: 100 * time.Millisecond})
	if err != nil {
		return nil, fmt.Errorf("open spool %s: %w", name, err)
	}
	j := &journal{db: db, bucket: []byte("spool/v1/" + name)}
	err = db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(j.bucket)
		if b == nil {
			if key, _ := tx.Cursor().First(); key != nil {
				return errors.New("spool file belongs to another queue or format")
			}
			_, err := tx.CreateBucket(j.bucket)
			return err
		}
		return b.ForEach(func(k, v []byte) error {
			var row entry[T]
			if len(k) != 8 || len(v) < 4 || binary.BigEndian.Uint32(v) != crc32.ChecksumIEEE(v[4:]) {
				return errors.New("invalid spool record checksum")
			}
			if json.Unmarshal(v[4:], &row) != nil || row.At.IsZero() {
				return errors.New("invalid spool record")
			}
			row.seq = binary.BigEndian.Uint64(k)
			q.rows = append(q.rows, row)
			return nil
		})
	})
	// 新建文件的目录项需要独立同步。Windows 不提供 Unix 目录同步语义。
	if err == nil && runtime.GOOS != "windows" {
		var parent *os.File
		parent, err = os.Open(dir)
		if err == nil {
			err = errors.Join(parent.Sync(), parent.Close())
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("recover spool %s: %w", name, err), db.Close())
	}
	q.disk = j
	return q, nil
}

// append 为同一请求的所有记录分配单调序号，并在同一文件事务中写入。
func (q *Queue[T]) appendDisk(rows []entry[T]) error {
	return q.disk.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(q.disk.bucket)
		for i := range rows {
			seq, err := b.NextSequence()
			if err != nil {
				return err
			}
			rows[i].seq = seq
			raw, err := json.Marshal(rows[i])
			if err != nil {
				return err
			}
			value := binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(raw))
			value = append(value, raw...)
			if err := b.Put(binary.BigEndian.AppendUint64(nil, seq), value); err != nil {
				return err
			}
		}
		return nil
	})
}

// ackDisk 只删除本次成功提交或永久拒绝的前缀，剩余后缀在进程中断后仍可重试。
func (q *Queue[T]) ackDisk(rows []entry[T]) error {
	return q.disk.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(q.disk.bucket)
		for i := range rows {
			key := binary.BigEndian.AppendUint64(nil, rows[i].seq)
			if err := b.Delete(key); err != nil {
				return err
			}
		}
		return nil
	})
}
