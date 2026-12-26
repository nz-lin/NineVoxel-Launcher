//go:build windows

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DataRootLockedMessage 是同一数据根已被其他进程占用时的统一错误文案。
const DataRootLockedMessage = "该数据目录正在被另一个 NineVoxel 进程使用。"

// ErrDataRootLocked 表示数据根锁已被其他进程或其他句柄持有。
var ErrDataRootLocked = errors.New(DataRootLockedMessage)

// DataRootLockFile 是数据根跨进程锁文件名。
const DataRootLockFile = ".ninevoxel-launcher.lock"

// DataRootLock 是数据根级跨进程独占锁（Windows LockFileEx）。
type DataRootLock struct {
	file *os.File
	path string
}

// AcquireDataRootLock 以非阻塞方式获取数据根的独占文件锁。
//
// 锁由操作系统在进程退出（含崩溃、被强杀）时自动释放，因此异常退出不会
// 留下永久的死锁；锁文件本身可以保留，下一次启动会重新打开并加锁。
func AcquireDataRootLock(root string) (*DataRootLock, error) {
	if root == "" {
		return nil, errors.New("数据目录不可用，无法获取进程锁。")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, errors.New("无法创建数据目录，无法获取进程锁。")
	}
	return acquireLockAtPath(filepath.Join(root, DataRootLockFile))
}

// acquireLockAtPath 在指定锁文件上获取独占锁（调用方负责创建所需目录）。
func acquireLockAtPath(lockPath string) (*DataRootLock, error) {
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, errors.New("无法打开数据目录锁文件。")
	}
	overlapped := new(windows.Overlapped)
	err = windows.LockFileEx(
		windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, overlapped,
	)
	if err != nil {
		_ = file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil, ErrDataRootLocked
		}
		return nil, errors.New("无法获取数据目录锁，请稍后重试。")
	}
	lock := &DataRootLock{file: file, path: lockPath}
	_ = lock.writeOwner()
	return lock, nil
}

// writeOwner 把持有者 PID 与启动时间写入锁文件，仅用于诊断。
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
	_, err := l.file.WriteString("pid=" + itoaOS(os.Getpid()) + " startedAt=" + time.Now().UTC().Format(time.RFC3339) + "\n")
	return err
}

// Release 释放跨进程锁并关闭句柄；重复调用安全。
func (l *DataRootLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	overlapped := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, overlapped)
	return file.Close()
}

// Path 返回锁文件路径（诊断与测试使用）。
func (l *DataRootLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// itoaOS 避免为一行诊断信息引入 strconv 之外的额外依赖；使用 strconv 更简单。
func itoaOS(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 12)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

var (
	user32DLL       = syscall.NewLazyDLL("user32.dll")
	messageBoxWProc = user32DLL.NewProc("MessageBoxW")
)

// ShowFatalError 用系统原生消息框展示启动失败原因（Windows）。
func ShowFatalError(title, message string) {
	titlePtr, titleErr := syscall.UTF16PtrFromString(title)
	messagePtr, messageErr := syscall.UTF16PtrFromString(message)
	if titleErr != nil || messageErr != nil {
		return
	}
	// MB_OK | MB_ICONERROR | MB_SETFOREGROUND
	_, _, _ = messageBoxWProc.Call(
		uintptr(unsafe.Pointer(messagePtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(0x00000010|0x00000000|0x00010000),
	)
}
