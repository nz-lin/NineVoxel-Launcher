package runtime

import (
	"errors"
	"os"
	"path/filepath"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/platform"
)

// openRuntimeDirectory is replaceable in tests so no desktop window is opened.
var openRuntimeDirectory = func(target string) error { return platform.Current.Directory.OpenDirectory(target) }

// OpenRuntimeFolder 打开数据根下的 runtimes 目录。
//
// 目录不存在时先创建：用户刚安装启动器、还没下载任何运行时也能打开。
func (s *RuntimeService) OpenRuntimeFolder() error {
	root, appErr := runtimeDataRoot()
	if appErr != nil {
		return appErr
	}
	target := filepath.Join(root, artifact.DirRuntimes)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return errors.New("无法创建运行时目录")
	}
	return openRuntimeDirectory(target)
}

// OpenDataFolder 打开游戏数据根目录（实例、存档与缓存所在位置）。
//
// 数据根由 artifact 解析并保证可写；目录不存在时先创建，避免刚安装时打开失败。
func (s *RuntimeService) OpenDataFolder() error {
	root, appErr := runtimeDataRoot()
	if appErr != nil {
		return appErr
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return errors.New("无法创建游戏数据目录")
	}
	return openRuntimeDirectory(root)
}
