package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// 许可文本随启动器二进制一起嵌入。
//
// 安装包与 .app 也会在安装目录 / Contents/Resources 下随附同样的文件（F-01），
// 应用内「关于与许可」直接读取内嵌副本：即使可执行文件被单独移动或用户删除了
// 安装目录中的文档，界面仍能展示完整许可文本。
//
//go:embed LICENSE THIRD_PARTY_NOTICES.md all:licenses
var legalAssets embed.FS

// LegalComponent 描述随发行物分发的一个第三方组件。
//
// 字段来自生成器产出的 licenses/manifest.json；前端「关于与许可」据此展示组件清单。
// 该结构是许可证内容的只读镜像，不包含任何本地路径或运行期状态。
type LegalComponent struct {
	// ID 为组件稳定标识，形如 go/<module path>、frontend/<包名> 或 java/asm。
	ID string `json:"id"`

	// Group 为组件分组：go、frontend 或 java。
	Group string `json:"group"`

	// Name 为组件名称（Go 模块路径、npm 包名或 Java 组件名）。
	Name string `json:"name"`

	// Version 为组件版本号；无版本号的组件为空串。
	Version string `json:"version"`

	// License 为组件许可的 SPDX 标识或说明。
	License string `json:"license"`

	// Note 为补充说明（例如许可文件取自同源仓库）。
	Note string `json:"note,omitempty"`

	// LicenseFiles 为该组件随附的许可文件相对路径（相对发行物根目录）。
	LicenseFiles []string `json:"licenseFiles"`
}

// LegalDocument 表示一份可在应用内查看的许可文本。
type LegalDocument struct {
	// Path 为相对发行物根目录的路径，例如 LICENSE 或 licenses/go/.../LICENSE。
	Path string `json:"path"`

	// Title 为界面展示标题。
	Title string `json:"title"`

	// Group 为文档分组：project、notice、go、frontend 或 java。
	Group string `json:"group"`

	// Content 为许可文本全文。
	Content string `json:"content"`
}

// LegalOverview 是「关于与许可」界面所需的许可信息快照。
type LegalOverview struct {
	// Components 为第三方组件清单，顺序与 licenses/manifest.json 一致。
	Components []LegalComponent `json:"components"`

	// Documents 为可查看的许可文本：项目 LICENSE、第三方声明，
	// 随后按组件顺序列出每个许可文件。
	Documents []LegalDocument `json:"documents"`
}

// legalManifest 对应 licenses/manifest.json 的文件结构。
type legalManifest struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Components    []legalManifestEntry `json:"components"`
}

// legalManifestEntry 是 manifest 中的单条组件记录。
type legalManifestEntry struct {
	ID           string   `json:"id"`
	Group        string   `json:"group"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	License      string   `json:"license"`
	Note         string   `json:"note,omitempty"`
	LicenseFiles []string `json:"licenseFiles"`
}

// LegalService 向前端提供项目许可与第三方许可文本。
//
// 对外只暴露只读的 Snapshot 方法；ServiceName 是 Wails 预留服务接口名，
// 不会出现在前端绑定中。服务不读取磁盘、不依赖网络，数据全部来自嵌入文件。
type LegalService struct{}

// ServiceName 返回服务名，便于 Wails 日志中识别本服务。
func (s *LegalService) ServiceName() string {
	return "LegalService"
}

// Snapshot 返回项目许可、第三方声明与全部第三方许可文本的只读快照。
//
// 文档顺序固定，便于前端稳定渲染：先项目 LICENSE，再 THIRD_PARTY_NOTICES.md，
// 随后按 licenses/manifest.json 中的组件顺序逐个列出许可文件。manifest 缺失或
// 解析失败时降级为按路径排序列出 licenses/ 下的文本，至少保证许可正文仍可查看。
func (s *LegalService) Snapshot() (LegalOverview, error) {
	overview := LegalOverview{
		Components: []LegalComponent{},
		Documents:  []LegalDocument{},
	}

	addDocument := func(filePath string, title string, group string) bool {
		content, err := legalAssets.ReadFile(filePath)
		if err != nil {
			return false
		}
		overview.Documents = append(overview.Documents, LegalDocument{
			Path:    filePath,
			Title:   title,
			Group:   group,
			Content: string(content),
		})
		return true
	}

	addDocument("LICENSE", "NineVoxel Launcher 许可（MIT）", "project")
	addDocument("THIRD_PARTY_NOTICES.md", "第三方声明与组件清单", "notice")

	rawManifest, manifestErr := legalAssets.ReadFile("licenses/manifest.json")
	if manifestErr == nil {
		var manifest legalManifest
		if err := json.Unmarshal(rawManifest, &manifest); err == nil && len(manifest.Components) > 0 {
			seen := make(map[string]bool, len(overview.Documents))
			for _, doc := range overview.Documents {
				seen[doc.Path] = true
			}
			for _, entry := range manifest.Components {
				overview.Components = append(overview.Components, LegalComponent{
					ID:           entry.ID,
					Group:        entry.Group,
					Name:         entry.Name,
					Version:      entry.Version,
					License:      entry.License,
					Note:         entry.Note,
					LicenseFiles: append([]string(nil), entry.LicenseFiles...),
				})

				// 以首个许可文件所在目录作为组件目录：目录名由生成器按组件 id 推出
				// （例如 java/asm 的目录是 asm），不能直接用展示名 Name（ASM）拼接。
				basePrefix := ""
				if len(entry.LicenseFiles) > 0 {
					basePrefix = path.Dir(entry.LicenseFiles[0]) + "/"
				}
				for _, filePath := range entry.LicenseFiles {
					if seen[filePath] {
						continue
					}
					title := formatLegalTitle(entry.Name, entry.Version, strings.TrimPrefix(filePath, basePrefix))
					if addDocument(filePath, title, entry.Group) {
						seen[filePath] = true
					}
				}
			}
			return overview, nil
		}
	}

	// 降级路径：manifest 不可用时仍按路径排序列出 licenses/ 下的许可文本，
	// 不因为清单文件损坏就让整个「关于与许可」页面不可用。
	var fallbackPaths []string
	_ = fs.WalkDir(legalAssets, "licenses", func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filePath == "licenses/manifest.json" {
			return nil
		}
		fallbackPaths = append(fallbackPaths, filePath)
		return nil
	})
	sort.Strings(fallbackPaths)
	seen := make(map[string]bool, len(overview.Documents))
	for _, doc := range overview.Documents {
		seen[doc.Path] = true
	}
	for _, filePath := range fallbackPaths {
		if seen[filePath] {
			continue
		}
		group := "other"
		parts := strings.Split(filePath, "/")
		if len(parts) >= 2 {
			group = parts[1]
		}
		if addDocument(filePath, strings.TrimPrefix(filePath, "licenses/"), group) {
			seen[filePath] = true
		}
	}
	return overview, nil
}

// formatLegalTitle 生成单个许可文件的展示标题。
//
// 标题包含组件名与版本，并附带许可文件相对组件目录的路径：
// 同一组件可能有多个许可文件（例如 modernc.org/sqlite 附带 3RD-PARTY 文本），
// Wails 等模块也可能在子目录内嵌其他许可，附带相对路径才能彼此区分。
func formatLegalTitle(name string, version string, relPath string) string {
	title := strings.TrimSpace(name)
	if trimmedVersion := strings.TrimSpace(version); trimmedVersion != "" {
		title += " " + trimmedVersion
	}
	if trimmedPath := strings.TrimSpace(relPath); trimmedPath != "" {
		title += " — " + trimmedPath
	}
	return title
}
