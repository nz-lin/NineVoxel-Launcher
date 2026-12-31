// Package fsutil 提供跨包共享的文件系统辅助函数。
//
// 原子写与带退避的目录/文件改名此前在多个业务包各自实现，行为细节容易漂移；
// 统一到本包后各调用方只关心路径、内容与权限。
package fsutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// WriteFileAtomic 在目标同目录创建临时文件，写入并同步后重命名替换目标。
//
// 父目录不存在时会自动创建；失败时清理临时文件，目标文件保持原内容。
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return WriteFileAtomicWithRename(path, data, perm, os.Rename)
}

// WriteFileAtomicWithRename 与 WriteFileAtomic 相同，但允许调用方注入 rename
// 实现（供测试模拟写入失败或平台特定替换逻辑）。
func WriteFileAtomicWithRename(path string, data []byte, perm os.FileMode, rename func(string, string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if rename == nil {
		rename = os.Rename
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	if perm != 0 {
		_ = os.Chmod(tempName, perm)
	}
	if err := rename(tempName, path); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	return nil
}

// WriteJSONAtomic 将 v 以缩进 JSON（末尾换行）原子写入目标文件。
func WriteJSONAtomic(path string, v any, perm os.FileMode) error {
	encoded, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(encoded, '\n'), perm)
}

// RenameWithRetry 带退避重试地重命名路径。
//
// Windows 上杀毒软件扫描、索引服务会在短时间内持有句柄，通常几十到几百毫秒后
// 释放；按 80ms 起步倍增重试 5 次，避免瞬时占用直接失败。
func RenameWithRetry(source, target string) error {
	return RenameWithRetryUsing(os.Rename, time.Sleep, source, target)
}

// RenameWithRetryUsing 是可注入重命名/等待函数的实现，供测试覆盖重试语义。
func RenameWithRetryUsing(rename func(string, string) error, wait func(time.Duration), source, target string) error {
	const attempts = 5
	delay := 80 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := rename(source, target); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt == attempts-1 {
			break
		}
		wait(delay)
		delay *= 2
	}
	return lastErr
}
