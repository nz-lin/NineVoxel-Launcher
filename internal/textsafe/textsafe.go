// Package textsafe 提供把外部命令/异常输出整理为可安全展示的单行摘要的公共工具。
package textsafe

import (
	"regexp"
	"strings"
)

var (
	pathLikePattern = regexp.MustCompile(`[A-Za-z]:[\\/][^\s"'<>|]*|\\\\[^\s"'<>|]*`)
	urlLikePattern  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>|]*`)
)

// SummaryOptions 控制摘要清洗规则。
type SummaryOptions struct {
	// MaxRunes 是摘要最大字符数；<=0 表示不截断。
	MaxRunes int
	// TruncateSuffix 是截断时追加的后缀（如 "…"）。
	TruncateSuffix string
	// PathPlaceholder 非空时把类绝对路径（Windows 盘符 / UNC）替换为该占位符。
	PathPlaceholder string
	// StripURLs 为 true 时把 URL 片段替换为空格，避免链接进入界面/日志。
	StripURLs bool
}

// SummarizeLine 按选项清洗单行摘要：去首尾空白、移除敏感片段、折叠空白并截断。
func SummarizeLine(line string, options SummaryOptions) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	if options.PathPlaceholder != "" {
		trimmed = pathLikePattern.ReplaceAllString(trimmed, options.PathPlaceholder)
	}
	if options.StripURLs {
		trimmed = urlLikePattern.ReplaceAllString(trimmed, " ")
	}
	trimmed = strings.Join(strings.Fields(trimmed), " ")
	if options.MaxRunes <= 0 {
		return trimmed
	}
	runes := []rune(trimmed)
	if len(runes) > options.MaxRunes {
		return string(runes[:options.MaxRunes]) + options.TruncateSuffix
	}
	return trimmed
}
