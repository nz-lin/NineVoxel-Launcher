package main

import (
	"fmt"
	"sort"
	"strings"
)

// noticesTitle 是 THIRD_PARTY_NOTICES.md 的一级标题。
const noticesTitle = "# 第三方声明（Third-Party Notices）"

// renderNotices 基于 manifest 组件顺序与许可文件字节渲染完整的
// THIRD_PARTY_NOTICES.md。
//
// 文档不包含任何生成时间戳，所有表格与章节顺序均由组件清单决定，保证幂等。
func renderNotices(components []*Component, files map[string][]byte) ([]byte, error) {
	var builder strings.Builder

	goComponents := filterByGroup(components, "go")
	frontendComponents := filterByGroup(components, "frontend")
	javaComponents := filterByGroup(components, "java")

	renderHeader(&builder)
	renderUnofficialStatement(&builder)
	renderOverview(&builder, goComponents, frontendComponents, javaComponents)
	renderWebView2Section(&builder)
	renderBuildTemplatesSection(&builder)
	renderGoTable(&builder, goComponents)
	renderFrontendTable(&builder, frontendComponents)
	renderJavaSection(&builder, javaComponents)
	renderRuntimeContentSection(&builder)
	if err := renderFullTexts(&builder, components, files); err != nil {
		return nil, err
	}

	return []byte(builder.String()), nil
}

// filterByGroup 返回指定分组的组件（输入已排序，结果保持顺序）。
func filterByGroup(components []*Component, group string) []*Component {
	result := make([]*Component, 0)
	for _, component := range components {
		if component.Group == group {
			result = append(result, component)
		}
	}
	return result
}

// renderHeader 输出文件顶部的生成说明与项目许可声明。
func renderHeader(builder *strings.Builder) {
	builder.WriteString(noticesTitle)
	builder.WriteString("\n\n")
	builder.WriteString("> 本文件由 `go run ./cmd/licensegen` 依据 `go.mod`、`frontend/package.json`、")
	builder.WriteString("`frontend/node_modules` 与覆盖层 Agent Jar 自动生成，**请勿手工编辑**；")
	builder.WriteString("依赖变更后请重新运行生成器并一并提交 `licenses/` 与本文件。\n>\n")
	builder.WriteString("> NineVoxel Launcher 以 MIT License 发布（见根目录 [`LICENSE`](./LICENSE)）。")
	builder.WriteString("本文件完整列出随发行物分发的第三方组件、许可标识与许可全文。\n\n")
}

// renderUnofficialStatement 输出非官方声明与 Minecraft 商标声明。
func renderUnofficialStatement(builder *strings.Builder) {
	builder.WriteString("## 非官方声明与商标\n\n")
	builder.WriteString("NineVoxel Launcher 是独立开发的非官方 Minecraft 启动器，与 Mojang Synergies AB、")
	builder.WriteString("Microsoft Corporation 无任何关联，亦未获得其认可、赞助或授权。\n\n")
	builder.WriteString("Minecraft 是 Mojang Synergies AB 的商标。本项目不随包分发 Minecraft 客户端、")
	builder.WriteString("游戏资源或 Java 运行时；相关内容在运行期由用户自行从官方或公开镜像下载，")
	builder.WriteString("详见下文「运行期第三方内容」。\n\n")
}

// renderOverview 输出组件总览表。
func renderOverview(builder *strings.Builder, goComponents, frontendComponents, javaComponents []*Component) {
	builder.WriteString("## 组件总览\n\n")
	builder.WriteString("| 分组 | 组件数量 | 许可类型 | 说明 |\n")
	builder.WriteString("| --- | ---: | --- | --- |\n")
	builder.WriteString(fmt.Sprintf("| Go 模块 | %d | MIT、BSD-3-Clause、BSD-2-Clause、ISC | 来自 `go.mod` 的全部 Require（直接依赖与间接依赖），含模块顶层及实际链接包目录中的随附许可文件 |\n", len(goComponents)))
	builder.WriteString(fmt.Sprintf("| 前端运行时包 | %d | MIT、ISC AND MIT、OFL-1.1 | 仅统计 `frontend/package.json` 的 `dependencies` 生产依赖闭包，不含 `devDependencies` |\n", len(frontendComponents)))
	builder.WriteString(fmt.Sprintf("| Java Agent | %d | %s | 覆盖层 Agent Jar 内嵌的 ASM 9.9.1 与 Noto Sans SC 2.004 字体许可（字体图集由构建期渲染） |\n",
		len(javaComponents), strings.Join(uniqueLicenseSummary(javaComponents), "、")))
	builder.WriteString(fmt.Sprintf("| **合计** | **%d** | — | 许可全文见文末「完整许可文本」 |\n\n",
		len(goComponents)+len(frontendComponents)+len(javaComponents)))
	builder.WriteString("> **Wails 内嵌运行时说明：** Wails v3 编译进主程序的前端运行时（`runtime.js`、")
	builder.WriteString("平台 shim 脚本等）由 Wails v3 的 MIT 许可覆盖，对应 Go 组件 ")
	builder.WriteString("`github.com/wailsapp/wails/v3 v3.0.0`，其许可文本见下文 Go 模块表与文末完整文本。\n\n")
}

// renderWebView2Section 输出 Microsoft Edge WebView2 引导程序专节。
func renderWebView2Section(builder *strings.Builder) {
	builder.WriteString("## Microsoft Edge WebView2 Runtime 引导程序\n\n")
	builder.WriteString("Windows 安装器通过 `build/windows/nsis/wails_tools.nsh` 中的 `wails.webview2runtime` 宏处理 ")
	builder.WriteString("Microsoft Edge WebView2 Runtime 依赖：安装时先读取注册表 ")
	builder.WriteString("`HKLM\\SOFTWARE\\WOW6432Node\\Microsoft\\EdgeUpdate\\Clients\\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`")
	builder.WriteString("（用户级安装时再检查 `HKCU` 对应键），若 Evergreen WebView2 Runtime 已安装则直接跳过；")
	builder.WriteString("**仅在检测不到运行时**时，才把 `MicrosoftEdgeWebview2Setup.exe` 释放到临时插件目录并执行：\n\n")
	builder.WriteString("```text\n")
	builder.WriteString("MicrosoftEdgeWebview2Setup.exe /silent /install\n")
	builder.WriteString("```\n\n")
	builder.WriteString("`MicrosoftEdgeWebview2Setup.exe` 是微软提供的 Evergreen Bootstrapper（在线引导程序）。")
	builder.WriteString("它在构建期由 `wails3 generate webview2bootstrapper -dir build/windows/nsis` 命令下载到 ")
	builder.WriteString("`build/windows/nsis/`（见 `build/windows/Taskfile.yml` 的 `create:nsis:installer` 任务），")
	builder.WriteString("该文件已在 `.gitignore` 中忽略（`build/windows/nsis/MicrosoftEdgeWebview2Setup.exe`），**不入库**。\n\n")
	builder.WriteString("该引导程序为微软专有、可再分发的安装器，按 Microsoft WebView2 Runtime 许可条款使用，")
	builder.WriteString("不属于本项目的开源许可清单，因此不在 `licenses/` 中复制其文本；引导程序安装的 WebView2 Runtime ")
	builder.WriteString("本身同样适用微软的 WebView2 Runtime 许可与发行条款。参考资料：\n\n")
	builder.WriteString("- WebView2 发行与分发说明：<https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution>\n")
	builder.WriteString("- WebView2 官方主页：<https://developer.microsoft.com/microsoft-edge/webview2/>\n\n")
}

// renderBuildTemplatesSection 保留 Wails v3 与 build/ 模板脚本的来源说明。
func renderBuildTemplatesSection(builder *strings.Builder) {
	builder.WriteString("## 桌面壳与构建模板\n\n")
	builder.WriteString("- **Wails v3**（MIT，Copyright (c) 2018-Present Lea Anthony）— 桌面应用框架及 `build/` 目录下的平台打包模板，")
	builder.WriteString("其 Go 模块许可文本见 `licenses/go/github.com/wailsapp/wails/v3/LICENSE`。")
	builder.WriteString("本项目仅将 Wails 作为构建框架使用，模板默认的应用图标、DMG 背景与磁盘图标均已替换为 NineVoxel 自有品牌素材，")
	builder.WriteString("与 Wails 项目无隶属或背书关系。\n")
	builder.WriteString("- `build/linux/appimage/build.sh`：Copyright (c) 2018-Present Lea Anthony，文件头保留 ")
	builder.WriteString("`SPDX-License-Identifier: MIT`。\n")
	builder.WriteString("- `build/windows/nsis/wails_tools.nsh` 中的 `APP_ASSOCIATE` 与 `APP_UNASSOCIATE` 宏改写自 ")
	builder.WriteString("nikku 的 gist（<https://gist.github.com/nikku/281d0ef126dbc215dd58bfd5b3a5cd5b>），")
	builder.WriteString("原文件注释保留了完整出处说明。\n\n")
}

// licenseFilesCell 把多个许可文件路径渲染为表格单元格内的换行代码路径。
func licenseFilesCell(component *Component) string {
	paths := make([]string, 0, len(component.LicenseFiles))
	for _, path := range component.LicenseFiles {
		paths = append(paths, "`"+path+"`")
	}
	return strings.Join(paths, "<br>")
}

// renderGoTable 输出 Go 模块许可表。
func renderGoTable(builder *strings.Builder, components []*Component) {
	builder.WriteString("## Go 模块\n\n")
	builder.WriteString("以下 16 个模块来自 `go.mod` 的全部 Require（直接依赖与间接依赖）；")
	builder.WriteString("嵌套许可文件按实际链接包目录（GOOS=windows/darwin/linux 并集）收集。\n\n")
	builder.WriteString("| 模块 | 版本 | 许可 | 随附许可文件路径 |\n")
	builder.WriteString("| --- | --- | --- | --- |\n")
	for _, component := range components {
		builder.WriteString(fmt.Sprintf("| `%s` | `%s` | %s | %s |\n",
			component.Name, component.Version, component.License, licenseFilesCell(component)))
	}
	builder.WriteString("\n")
}

// renderFrontendTable 输出前端运行时依赖表。
func renderFrontendTable(builder *strings.Builder, components []*Component) {
	builder.WriteString("## 前端运行时依赖\n\n")
	builder.WriteString("以下 7 个包来自 `frontend/package.json` 的 `dependencies` 生产依赖闭包")
	builder.WriteString("（按 Node 解析规则遍历 `node_modules`，不含 devDependencies）。\n\n")
	builder.WriteString("| 组件 | 版本 | 许可 | 随附许可文件路径 |\n")
	builder.WriteString("| --- | --- | --- | --- |\n")
	for _, component := range components {
		builder.WriteString(fmt.Sprintf("| `%s` | `%s` | %s | %s |\n",
			component.Name, component.Version, component.License, licenseFilesCell(component)))
	}
	builder.WriteString("\n")
	builder.WriteString("> `@wailsio/runtime` 发布包内未携带 LICENSE 文件，其许可文本回退复制自同源 Wails v3 ")
	builder.WriteString("Go 模块 `github.com/wailsapp/wails/v3 v3.0.0` 根目录的 MIT LICENSE，")
	builder.WriteString("并在 `licenses/manifest.json` 该组件的 `note` 字段中注明。\n\n")
}

// renderJavaSection 输出 Java Agent 内嵌第三方组件（ASM 与字体图集源字体）说明。
func renderJavaSection(builder *strings.Builder, components []*Component) {
	builder.WriteString("## Java Agent 第三方组件\n\n")
	builder.WriteString("覆盖层 Agent `internal/launch/overlayagent/ninevoxel-overlay-agent.jar` 随附以下第三方组件；")
	builder.WriteString("Jar 内的许可文本由生成器原样提取到 `licenses/java/` 下。\n\n")
	for _, component := range components {
		switch component.ID {
		case "java/asm":
			builder.WriteString("ASM 9.9.1 以重定位字节码形式内嵌于 Jar（原包名 `org.objectweb.asm` 被重定位为 ")
			builder.WriteString("`com.ninezhou.ninevoxel.overlay.asm`），由 `scripts/build-overlay-agent.sh` 从 Maven Central ")
			builder.WriteString("获取后打包；Jar 内 `META-INF/LICENSE-ASM.txt` 随附 BSD-3-Clause 许可文本，")
			builder.WriteString("生成器将其原样提取到 `licenses/java/asm/LICENSE-ASM.txt`。\n\n")
		case "java/noto-sans-sc":
			builder.WriteString("Noto Sans SC 2.004 是覆盖层字体图集的源字体（SIL OFL-1.1），由 `scripts/build-overlay-agent.sh` ")
			builder.WriteString("按固定版本下载并校验 SHA-256；构建期由 `FontAtlasGen` 使用该字体渲染 `font.png` / `font.txt`。")
			builder.WriteString("Jar 内 `META-INF/LICENSE-NotoSansSC.txt` 随附版权声明与 OFL 许可全文，")
			builder.WriteString("生成器将其原样提取到 `licenses/java/noto-sans-sc/OFL.txt`。\n\n")
		}
	}
	for _, component := range components {
		builder.WriteString(fmt.Sprintf("- 组件：`%s` %s；许可：%s；许可文件：`%s`\n\n",
			component.Name, component.Version, component.License, component.LicenseFiles[0]))
	}
}

// uniqueLicenseSummary 返回组件许可标识去重排序后的列表，用于总览表。
func uniqueLicenseSummary(components []*Component) []string {
	seen := make(map[string]bool)
	for _, component := range components {
		for _, id := range strings.Split(component.License, " AND ") {
			id = strings.TrimSpace(id)
			if id != "" {
				seen[id] = true
			}
		}
	}
	result := make([]string, 0, len(seen))
	for id := range seen {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

// renderRuntimeContentSection 输出运行期第三方内容说明。
func renderRuntimeContentSection(builder *strings.Builder) {
	builder.WriteString("## 运行期第三方内容\n\n")
	builder.WriteString("本启动器不随仓库或发行包分发 Minecraft 客户端、Java 运行时（JRE/JDK）、")
	builder.WriteString("游戏运行库（LWJGL、Forge/Fabric/NeoForge/Quilt 等）及任何游戏资源文件；")
	builder.WriteString("这些内容在运行期由启动器从官方源或公开镜像按需下载，其许可与条款适用各自权利人。\n\n")
	builder.WriteString("Minecraft 是 Mojang Synergies AB 的商标；本项目为非官方启动器，")
	builder.WriteString("与 Mojang Synergies AB / Microsoft Corporation 无关联，亦未获其认可。\n\n")
}

// componentRelativePath 返回许可文件相对于组件目录的路径（根目录文件即文件名）。
//
// 组件目录由 ID 推导（java/asm 的目录是 licenses/java/asm/，与展示名 ASM 不同），
// 不能直接用 Group+Name 拼接。
func componentRelativePath(component *Component, licenseFile string) string {
	idSuffix := strings.TrimPrefix(component.ID, component.Group+"/")
	componentDir := "licenses/" + component.Group + "/" + idSuffix + "/"
	return strings.TrimPrefix(licenseFile, componentDir)
}

// renderFullTexts 按 manifest 组件顺序逐个输出许可文件全文。
func renderFullTexts(builder *strings.Builder, components []*Component, files map[string][]byte) error {
	builder.WriteString("## 完整许可文本\n\n")
	builder.WriteString("以下按 `licenses/manifest.json` 的组件顺序，逐个给出许可文件的相对路径与逐字全文。")
	builder.WriteString("代码围栏长度按正文最长反引号序列动态选择，以保证文本完整不被截断。\n\n")

	for _, component := range components {
		for _, licenseFile := range component.LicenseFiles {
			data, ok := files[licenseFile]
			if !ok {
				return fmt.Errorf("渲染许可全文时找不到文件数据：%s", licenseFile)
			}
			content := normalizeLineEndings(string(data))
			relativeName := componentRelativePath(component, licenseFile)

			title := fmt.Sprintf("%s %s — %s", component.Name, component.Version, relativeName)
			builder.WriteString("### " + title + "\n\n")
			builder.WriteString("许可文件路径：`" + licenseFile + "`\n\n")

			fence := markdownFence(content)
			builder.WriteString(fence + "text\n")
			builder.WriteString(content)
			if !strings.HasSuffix(content, "\n") {
				builder.WriteString("\n")
			}
			builder.WriteString(fence + "\n\n")
		}
	}
	return nil
}

// normalizeLineEndings 把 CRLF/CR 统一为 LF，保证生成文档为 LF 且可幂等复现。
// 复制到 licenses/ 的原始文件仍按字节原样保存，不受此规范化影响。
func normalizeLineEndings(content string) string {
	replacer := strings.NewReplacer("\r\n", "\n", "\r", "\n")
	return replacer.Replace(content)
}

// sortedLicensePaths 供测试与外部校验复用：返回组件全部许可路径的排序副本。
func sortedLicensePaths(component *Component) []string {
	paths := append([]string(nil), component.LicenseFiles...)
	sort.Strings(paths)
	return paths
}
