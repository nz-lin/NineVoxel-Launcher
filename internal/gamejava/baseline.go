package gamejava

import (
	"regexp"
	"strings"
)

// legacyReleasePattern 匹配 1.16.5 及更早时代仍在用的正式版本号。
var legacyReleasePattern = regexp.MustCompile(`^1\.([0-9]{1,2})(?:\.[0-9]{1,3}){0,3}$`)

// LegacyBaselineForRelease 返回旧版 Minecraft 正式版的保守 Java 基线。
//
// 1.16.5 及更早的正式版（例如 1.6.4、1.7.10、1.12.2）在 Java 8 上运行，
// 返回 8；1.17 起由版本元数据声明，返回 0。空串、加载器版本 ID、快照与
// 预发布版本号返回 0，不做猜测。
func LegacyBaselineForRelease(version string) int {
	matches := legacyReleasePattern.FindStringSubmatch(strings.TrimSpace(version))
	if len(matches) != 2 {
		return 0
	}
	minor := 0
	for _, char := range matches[1] {
		minor = minor*10 + int(char-'0')
	}
	if minor <= 16 {
		return 8
	}
	return 0
}
