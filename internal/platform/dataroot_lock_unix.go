//go:build !windows

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// DataRootLockedMessage 是同一数据根已被其他进程占用时的统一错误文案。
const DataRootLockedMessage = "该数据目录正在被另一个 NineVoxel 进程使用。"

// ErrDataRootLocked 表示数据根锁已被其他进程或其他句柄持有。
var ErrDataRootLocked = errors.New(DataRootLockedMessage)

// DataRootLockFile 是数据根跨进程锁文件名。
const DataRootLockFile = ".ninevoxel-launcher.lock"

// DataRootLock 是数据根级跨进程独占锁（POSIX flock）。
type DataRootLock struct {
	file *os.File
	path string
}

// AcquireDataRootLock 以非阻塞方式获取数据根的独占文件锁。
func AcquireDataRootLock(root string) (*DataRootLock, error) {
	if root == "" {
		return nil, errors.New("数据目录不可用，无法获取进程锁。")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, errors.New("无法创建数据目录，无法获取进程锁。")
	}
	return acquireLockAtPath(filepath.Join(root, DataRootLockFile))
}

// acquireLockAtPath 在指定锁文件上获取独占 flock（调用方负责创建所需目录）。
func acquireLockAtPath(lockPath string) (*DataRootLock, error) {
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, errors.New("无法打开数据目录锁文件。")
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrDataRootLocked
		}
		return nil, errors.New("无法获取数据目录锁，请稍后重试。")
	}
	lock := &DataRootLock{file: file, path: lockPath}
	_ = lock.writeOwner()
	return lock, nil
}

func (l *DataRootLock) writeOwner() error {
	if l == nil || l.file == nil {
		return errors.New("锁未持有")
	}
	if err := l.file.Truncate(0); err != nil {
		return err
	}
	if _, err := l.file.Seek(0, 0); err != nil {
		return err
	}
	_, err := l.file.WriteString("pid=" + strconv.Itoa(os.Getpid()) + " startedAt=" + time.Now().UTC().Format(time.RFC3339) + "\n")
	return err
}

// Release 释放跨进程锁并关闭句柄；重复调用安全。
func (l *DataRootLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
	return file.Close()
}

// Path 返回锁文件路径（诊断与测试使用）。
func (l *DataRootLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// ShowFatalError 在非 Windows 平台无原生消息框，错误由 stderr/启动日志呈现。
func ShowFatalError(_, _ string) {}
