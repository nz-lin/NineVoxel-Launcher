// Package javaversion 提供 `java -version` 输出的统一解析。
//
// 启动器多个子系统（启动校验、运行时探测、加载器处理器诊断）都需要从同一份
// 版本输出里提取 Java 主版本；此前各自维护一份正则，容易随格式变化产生分歧。
// 本包只包含纯函数，不访问文件系统、不启动进程。
package javaversion

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// versionPattern 匹配带引号的版本行，例如 `openjdk version "17.0.9"`。
	versionPattern = regexp.MustCompile(`(?i)(?:java|openjdk)\s+version\s+"([^"]+)"`)

	// buildPattern 匹配 `(build 21.0.1+12-LTS-29)` 一类构建行。
	buildPattern = regexp.MustCompile(`(?i)(?:Runtime Environment|Server VM|64-Bit Server VM|32-Bit Server VM)\s+\(build\s+([^)]+)\)`)

	// leadingVersionPattern 匹配版本串开头的数字段（`17.0.9` → `17`）。
	leadingVersionPattern = regexp.MustCompile(`^([0-9]+)`)

	// legacyVersionPrefixPattern 匹配 `1.8.0_x` 这类旧式版本串。
	legacyVersionPrefixPattern = regexp.MustCompile(`^1\.([0-9]+)`)
)

// Result 是一次版本输出解析的结果。
type Result struct {
	Major int
	Full  string
	Line  string
}

// ParseMajorString 把版本串转换为主版本号。
//
// 规则：`1.x`（x >= 2）取第二段（旧式 JDK 语义）；其余取开头第一段数字。
func ParseMajorString(version string) (int, bool) {
	trimmed := strings.TrimSpace(version)
	if trimmed == "" {
		return 0, false
	}
	if matches := legacyVersionPrefixPattern.FindStringSubmatch(trimmed); len(matches) >= 2 {
		if major, err := strconv.Atoi(matches[1]); err == nil && major >= 2 {
			return major, true
		}
	}
	if matches := leadingVersionPattern.FindStringSubmatch(trimmed); len(matches) >= 2 {
		if major, err := strconv.Atoi(matches[1]); err == nil {
			return major, true
		}
	}
	return 0, false
}

// Parse 解析合并后的 `java -version` 输出。
//
// 优先级：带引号的 `java|openjdk version "..."` 行 → `(build ...)` 行。
func Parse(output string) (Result, bool) {
	lines := strings.Split(output, "\n")
	for _, pattern := range []*regexp.Regexp{versionPattern, buildPattern} {
		for _, line := range lines {
			matches := pattern.FindStringSubmatch(line)
			if len(matches) < 2 {
				continue
			}
			if major, ok := ParseMajorString(matches[1]); ok {
				return Result{Major: major, Full: strings.TrimSpace(matches[1]), Line: line}, true
			}
		}
	}
	return Result{}, false
}

// ParseMajor 返回输出中的 Java 主版本号；无法解析时返回 0 与 false。
func ParseMajor(output string) (int, bool) {
	result, ok := Parse(output)
	if !ok {
		return 0, false
	}
	return result.Major, true
}
