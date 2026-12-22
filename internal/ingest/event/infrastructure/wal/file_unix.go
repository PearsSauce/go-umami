//go:build !windows

package wal

import (
	"errors"
	"os"
	"path/filepath"
)

func openDataFile(path string, truncate bool) (*os.File, error) {
	flags := os.O_RDWR | os.O_CREATE
	if truncate {
		flags |= os.O_TRUNC
	}
	return os.OpenFile(path, flags, 0o600)
}

// 新建文件和压缩重命名后，目录项也必须同步，避免重启后回到旧文件。
func syncWALDir(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
