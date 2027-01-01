package main

import (
	"os"
	"path/filepath"
	"strings"
)

// evalRealPath 返回路径解析所有符号链接与 Windows 目录 junction 后的真实路径。
//
// 标准库 filepath.EvalSymlinks 在 Windows 上只识别 IO_REPARSE_TAG_SYMLINK，
// 不识别 pnpm 大量使用的目录 junction（IO_REPARSE_TAG_MOUNT_POINT）；此时
// EvalSymlinks 原样返回路径且不报错，会导致从 junction 路径向上查找 node_modules
// 时看不到 .pnpm 虚拟存储中的同级依赖。os.Readlink 对 junction 同样能读出目标，
// 因此这里逐段解析并在 Readlink 命中时展开，最后再用 EvalSymlinks 兜底。
func evalRealPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	volume := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(abs, volume)), "/")
	parts := strings.Split(rest, "/")

	current := volume + string(filepath.Separator)
	if volume == "" {
		current = string(filepath.Separator)
	}
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)

		// Readlink 同时覆盖 Unix 符号链接与 Windows junction；普通目录会返回错误。
		if target, readErr := os.Readlink(current); readErr == nil && target != "" {
			if filepath.IsAbs(target) {
				current = filepath.Clean(target)
			} else {
				current = filepath.Clean(filepath.Join(filepath.Dir(current), target))
			}
			continue
		}

		// 非链接段交给 EvalSymlinks 处理其余平台/类型的重解析点。
		if resolved, evalErr := filepath.EvalSymlinks(current); evalErr == nil {
			current = resolved
		}
	}

	// 目标可能仍是链接，再做一轮最终展开。
	for range 40 {
		target, readErr := os.Readlink(current)
		if readErr != nil || target == "" {
			break
		}
		if filepath.IsAbs(target) {
			current = filepath.Clean(target)
		} else {
			current = filepath.Clean(filepath.Join(filepath.Dir(current), target))
		}
	}
	if resolved, err := filepath.EvalSymlinks(current); err == nil {
		current = resolved
	}
	return filepath.Clean(current), nil
}
