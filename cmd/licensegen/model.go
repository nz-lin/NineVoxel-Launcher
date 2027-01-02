package main

import "sort"

// Component 是 manifest.json 中的一个第三方组件记录。
//
// JSON 字段顺序即 manifest 的稳定输出顺序，调整字段时需同步评估下游
// legalservice.go 的只读镜像结构；SchemaVersion 固定为 1，schema 不可随意改动。
type Component struct {
	// ID 为组件稳定标识：go/<module path>、frontend/<包名> 或 java/<组件名>。
	ID string `json:"id"`

	// Group 为组件分组：go、frontend 或 java。
	Group string `json:"group"`

	// Name 为组件名称：Go 模块路径、npm 包名或 Java 组件名。
	Name string `json:"name"`

	// Version 为组件版本号；无版本号时为空串。
	Version string `json:"version"`

	// License 为依据许可正文识别出的 SPDX 标识；多许可组合以 " AND " 连接。
	License string `json:"license"`

	// Note 为可选补充说明，例如许可文件取自同源仓库。
	Note string `json:"note,omitempty"`

	// LicenseFiles 为相对仓库根的斜杠分隔许可文件路径，按字典序排列。
	LicenseFiles []string `json:"licenseFiles"`

	// files 保存该组件每个许可文件的完整字节，键为仓库根相对路径，
	// 仅用于渲染与落盘，不进入 manifest JSON。
	files map[string][]byte
}

// Manifest 对应 licenses/manifest.json 的顶层结构。
type Manifest struct {
	// SchemaVersion 为 manifest schema 版本，当前固定为 1。
	SchemaVersion int `json:"schemaVersion"`

	// Components 按 go、frontend、java 的顺序排列，组内按 name 升序。
	Components []*Component `json:"components"`
}

// Artifacts 是一次完整生成的全部产物。
type Artifacts struct {
	// Components 为排序后的组件清单。
	Components []*Component

	// Files 为 licenses/ 目录下全部文件（含 manifest.json），
	// 键为相对仓库根的斜杠路径。
	Files map[string][]byte

	// Notices 为根目录 THIRD_PARTY_NOTICES.md 的完整内容。
	Notices []byte
}

// groupRank 规定 manifest 与声明文档中的组件分组顺序。
func groupRank(group string) int {
	switch group {
	case "go":
		return 0
	case "frontend":
		return 1
	case "java":
		return 2
	default:
		return 9
	}
}

// sortComponents 按分组顺序与 name 升序原地排序组件，保证输出稳定。
func sortComponents(components []*Component) {
	sort.Slice(components, func(i, j int) bool {
		ri, rj := groupRank(components[i].Group), groupRank(components[j].Group)
		if ri != rj {
			return ri < rj
		}
		return components[i].Name < components[j].Name
	})
}
