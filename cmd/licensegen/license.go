package main

import (
	"regexp"
	"sort"
	"strings"
)

// goLicensePrefixes 是 Go 模块根目录与嵌套目录中视为许可/声明文件的
// 大小写不敏感前缀，覆盖 LICENSE、LICENCE、COPYING、NOTICE、PATENTS 五类。
var goLicensePrefixes = []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS"}

// frontendLicensePrefixes 是前端包根部的许可文件前缀；前端不收集 PATENTS。
var frontendLicensePrefixes = []string{"LICENSE", "LICENCE", "COPYING", "NOTICE"}

// spdxIDPattern 匹配正文中显式声明的 SPDX 标识，例如
// "SPDX-License-Identifier: MIT" 或 "SPDX-License-Identifier: BSD-3-Clause"。
var spdxIDPattern = regexp.MustCompile(`SPDX-License-Identifier:\s*([A-Za-z0-9][A-Za-z0-9.+\-]*)`)

// isLicenseFileName 判断文件名是否以给定前缀之一开头（大小写不敏感）。
//
// 使用前缀匹配而非精确文件名，以覆盖 LICENSE-MIT、LICENSE-3RD-PARTY.md、
// LICENSE-SQLITE_VEC 等带后缀的许可文件。
func isLicenseFileName(name string, prefixes []string) bool {
	upper := strings.ToUpper(name)
	for _, prefix := range prefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// whitespacePattern 把许可正文中的换行、制表符等连续空白折叠为单个空格，
// 因为各许可文本常按 80 列硬换行，标志性短语可能被换行截断。
var whitespacePattern = regexp.MustCompile(`\s+`)

// detectLicenseIDs 根据许可文件正文识别 SPDX 许可标识。
//
// 一个文件可能同时包含多个许可（例如 lucide-react 的 LICENSE 同时包含
// ISC 与 Feather 部分的 MIT 文本），因此返回去重并按字典序排列的标识列表。
// 识别基于常见许可全文的标志性条款，不依赖文件头或包元数据。
func detectLicenseIDs(content string) []string {
	// 归一化：转小写、把弯引号统一为直引号、折叠所有空白，消除排版差异。
	normalized := strings.ToLower(content)
	normalized = strings.NewReplacer(
		"“", "\"", "”", "\"",
		"‘", "'", "’", "'",
	).Replace(normalized)
	normalized = whitespacePattern.ReplaceAllString(normalized, " ")

	found := make(map[string]struct{})

	add := func(id string) {
		found[id] = struct{}{}
	}

	// SIL Open Font License 1.1：字体包的 LICENSE 正文含完整 OFL 文本。
	if strings.Contains(normalized, "sil open font license") &&
		strings.Contains(normalized, "version 1.1") {
		add("OFL-1.1")
	}

	// ISC：标准 ISC 许可的标志性授权句与作者免责声明，且不含 BSD 的
	// “Redistribution and use in source and binary forms” 条款。
	isISC := strings.Contains(normalized, "permission to use, copy, modify, and/or distribute") ||
		strings.Contains(normalized, "permission to use, copy, modify, and distribute")
	if isISC &&
		strings.Contains(normalized, `the software is provided "as is"`) &&
		strings.Contains(normalized, "author disclaims") &&
		!strings.Contains(normalized, "redistribution and use in source and binary forms") {
		add("ISC")
	}

	// BSD 系列：先区分三条款（含背书禁止条款）与两条款。
	isBSD := strings.Contains(normalized, "redistribution and use in source and binary forms")
	if isBSD {
		hasEndorsement := strings.Contains(normalized, "endorse or promote") &&
			(strings.Contains(normalized, "neither the name") ||
				strings.Contains(normalized, "neither the names"))
		if hasEndorsement {
			add("BSD-3-Clause")
		} else {
			add("BSD-2-Clause")
		}
	}

	// MIT（Expat）：授权句 + 自由使用条款 + 免责声明。
	if strings.Contains(normalized, "permission is hereby granted, free of charge") &&
		(strings.Contains(normalized, "to deal in the software") ||
			strings.Contains(normalized, "furnished to do so")) &&
		strings.Contains(normalized, `the software is provided "as is"`) {
		add("MIT")
	}

	// 显式 SPDX 声明作为补充信号（例如构建脚本或第三方声明文件）。
	for _, match := range spdxIDPattern.FindAllStringSubmatch(content, -1) {
		add(match[1])
	}

	if len(found) == 0 {
		return nil
	}
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// primaryLicenseIDs 选择组件的“主许可文件”并识别其许可标识。
//
// 组件级 license 字段只依据根部主许可文件（优先精确名为 LICENSE/LICENCE
// 的文件，否则取字典序第一个），避免把 LICENSE-SQLITE（公有领域 dedication）、
// PATENTS（专利授权附加文本）等附加文件误并入组件 SPDX；主文件识别失败时
// 依次尝试其余根部许可文件。返回的标识已排序，多许可使用 " AND " 连接。
func primaryLicenseIDs(rootFiles map[string][]byte) ([]string, error) {
	names := make([]string, 0, len(rootFiles))
	for name := range rootFiles {
		names = append(names, name)
	}
	sort.Strings(names)

	ordered := make([]string, 0, len(names))
	for _, preferred := range []string{"LICENSE", "LICENCE"} {
		for _, name := range names {
			if strings.EqualFold(name, preferred) {
				ordered = append(ordered, name)
			}
		}
	}
	for _, name := range names {
		if !containsString(ordered, name) {
			ordered = append(ordered, name)
		}
	}

	for _, name := range ordered {
		if ids := detectLicenseIDs(string(rootFiles[name])); len(ids) > 0 {
			return ids, nil
		}
	}
	return nil, errNoLicenseDetected
}

// joinLicenseIDs 将识别出的多个 SPDX 标识组合为 manifest 中的 license 字符串。
func joinLicenseIDs(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	return strings.Join(sorted, " AND ")
}

// containsString 判断切片是否包含目标字符串。
func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// markdownFence 返回可安全包裹 content 的反引号围栏长度。
//
// 围栏长度取 3 与正文中最长连续反引号游程 +1 的较大值，确保正文内任何
// 反引号序列都不会提前闭合代码围栏，避免许可全文中的 ``` 破坏 Markdown。
func markdownFence(content string) string {
	maxRun := 0
	current := 0
	for _, r := range content {
		if r == '`' {
			current++
			if current > maxRun {
				maxRun = current
			}
		} else {
			current = 0
		}
	}
	length := maxRun + 1
	if length < 3 {
		length = 3
	}
	return strings.Repeat("`", length)
}
