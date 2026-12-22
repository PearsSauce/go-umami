package wal

import (
	"errors"
	"os"
	"syscall"
)

func lockWAL(path string) (*os.File, error) {
	// 锁文件禁止任何共享方式。进程异常退出时由系统释放句柄。
	f, err := createWALFile(path, 0, syscall.OPEN_ALWAYS)
	const sharingViolation = syscall.Errno(32) // ERROR_SHARING_VIOLATION
	if errors.Is(err, sharingViolation) {
		return nil, ErrLocked
	}
	return f, err
}

func openDataFile(path string, truncate bool) (*os.File, error) {
	mode := uint32(syscall.OPEN_ALWAYS)
	if truncate {
		mode = syscall.CREATE_ALWAYS
	}
	// 压缩时数据文件和临时文件仍在使用，需允许替换已打开的路径。
	return createWALFile(path, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, mode)
}

func createWALFile(path string, share, mode uint32) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, share, nil, mode, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// Windows 不提供与 Unix 目录 fsync 对等的操作，仅同步数据文件。
func syncWALDir(string) error { return nil }
