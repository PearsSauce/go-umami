package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalidObjectKey 拦截包含路径穿越或跨站前缀越界的对象键。
var ErrInvalidObjectKey = errors.New("blobstore: invalid object key")

// Store 定义 Session Replay 与热图快照的异构大对象存储接口。
// 全部读写必须在数据库事务外执行（规范 §4.4）。
type Store interface {
	Put(ctx context.Context, key string, r io.Reader) (int64, error)
	GetRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// LocalFS 为 MVP 单二进制起步提供的本地持久化卷实现。
type LocalFS struct {
	root string
}

// NewLocalFS 创建绑定到固定根目录的本地对象存储。
func NewLocalFS(root string) (*LocalFS, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve blob root: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	return &LocalFS{root: absRoot}, nil
}

func (l *LocalFS) resolvePath(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return "", ErrInvalidObjectKey
	}
	clean := filepath.Clean(filepath.Join(l.root, key))
	if !strings.HasPrefix(clean, l.root+string(filepath.Separator)) {
		return "", ErrInvalidObjectKey
	}
	return clean, nil
}

func (l *LocalFS) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	target, err := l.resolvePath(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return 0, fmt.Errorf("mkdir blob parent: %w", err)
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open blob target: %w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	n, err := io.Copy(f, r)
	if err != nil {
		return 0, fmt.Errorf("write blob: %w", err)
	}
	return n, nil
}

func (l *LocalFS) GetRange(_ context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	target, err := l.resolvePath(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, fmt.Errorf("open blob: %w", err)
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("seek blob: %w", err)
		}
	}
	if length <= 0 {
		return f, nil
	}
	return &limitedReadCloser{Reader: io.LimitReader(f, length), Closer: f}, nil
}

func (l *LocalFS) Delete(_ context.Context, key string) error {
	target, err := l.resolvePath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete blob: %w", err)
	}
	return nil
}

type limitedReadCloser struct {
	io.Reader
	io.Closer
}
