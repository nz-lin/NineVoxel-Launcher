// Package buildinfo 提供启动器构建元信息（版本号与对外 User-Agent）。
//
// 版本号是单一真相源：运行期展示、启动占位符 `${launcher_version}`、
// 覆盖层 Agent 参数与各 HTTP 客户端的 User-Agent 都从这里取值，
// 不再在多个包里各写一份字面量。
//
// 默认值需与 build/config.yml 的 info.version 保持一致（安装包元数据
// 由 Wails 构建配置生成，无法在运行期读取）；发布构建可再通过
// -ldflags "-X example.com/ninevoxel/launcher/internal/buildinfo.Version=x.y.z"
// 覆盖运行期版本号，避免两处漂移。
package buildinfo

import "strings"

// Version 是启动器版本号。使用变量而不是常量，以便通过 -ldflags -X 注入。
var Version = "0.1.0"

// ProductName 是产品标识（用于 User-Agent 与参数占位符）。
const ProductName = "NineVoxelLauncher"

// UserAgent 返回带版本号的产品标识，形如 NineVoxelLauncher/0.1.0。
func UserAgent() string {
	version := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	if version == "" {
		version = "dev"
	}
	return ProductName + "/" + version
}
