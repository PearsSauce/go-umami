//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package wal

import (
	"errors"
	"os"
)

// 不支持路径独占的平台必须拒绝打开，避免多个进程覆盖同一日志。
func lockWAL(string) (*os.File, error) {
	return nil, errors.ErrUnsupported
}
