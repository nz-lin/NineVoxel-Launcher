package instance

import (
	"os"
	"path/filepath"
	"strings"
)

// 本文件为实例列表提供真实的内容统计：直接扫描实例自己的 .minecraft 目录，
// 不使用任何固定值。统计失败时返回 0，不影响列表本身。

// fillContentStats 填充模组、光影包、资源包数量。
func (s *InstanceService) fillContentStats(item Instance) Instance {
	game, err := s.gameDir(item)
	if err != nil {
		return item
	}
	item.ModsCount = countMods(filepath.Join(game, "mods"))
	item.ShaderCount = countEntries(filepath.Join(game, "shaderpacks"), func(name string) bool {
		return strings.HasSuffix(strings.ToLower(name), ".zip")
	}, true)
	item.ResourcePackCount = countEntries(filepath.Join(game, "resourcepacks"), func(name string) bool {
		return strings.HasSuffix(strings.ToLower(name), ".zip")
	}, true)
	return item
}

// countMods 统计启用的 .jar 与停用的 .jar.disabled 模组文件。
func countMods(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := strings.ToLower(entry.Name())
		if strings.HasSuffix(name, ".jar") || strings.HasSuffix(name, ".jar.disabled") {
			count++
		}
	}
	return count
}

// countEntries 统计目录中符合文件名条件或（allowDir 时）为目录的普通条目。
func countEntries(dir string, acceptFile func(string) bool, allowDir bool) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if entry.IsDir() {
			if allowDir {
				count++
			}
			continue
		}
		if acceptFile(name) {
			count++
		}
	}
	return count
}
