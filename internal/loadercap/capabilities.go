// Package loadercap 提供构建期固定的“Minecraft 版本 → 可安装加载器类型”快照。
//
// 快照只有加载器种类，不保存加载器版本列表；后者仍由官方目录在用户选择加载器后
// 查询。后端用同一份快照做版本列表标识与创建前提示，前端用它同步渲染按钮，避免
// 每次切换版本都等待四个在线可用性请求返回。
package loadercap

import (
	_ "embed"
	"encoding/json"
)

const (
	// BlockForgeLegacyUnsupported 表示该版本属于明确不做 Forge 支持的 1.5.1 及以前。
	BlockForgeLegacyUnsupported = "forge_legacy_unsupported"
	// BlockNoOfficialBuild 表示官方目录没有该加载器在此 Minecraft 版本下的构建。
	BlockNoOfficialBuild = "no_official_build"
)

// VersionCapability 是一个已知 Minecraft 版本的加载器能力。
type VersionCapability struct {
	// Loaders 是当前产品可安装的加载器类型，不包含具体加载器版本。
	Loaders []string `json:"loaders"`
	// Blocked 以加载器类型为键记录不可安装原因；未列出的加载器仍可能是官方无构建。
	Blocked map[string]string `json:"blocked,omitempty"`
}

// Snapshot 是构建期生成的完整能力快照。
type Snapshot struct {
	SchemaVersion int                          `json:"schemaVersion"`
	Versions      map[string]VersionCapability `json:"versions"`
}

//go:embed capabilities.json
var embeddedJSON []byte

var embedded Snapshot

func init() {
	if err := json.Unmarshal(embeddedJSON, &embedded); err != nil {
		panic("loadercap: 内置加载器能力快照损坏: " + err.Error())
	}
	if embedded.SchemaVersion != 1 {
		panic("loadercap: 不支持的加载器能力快照版本")
	}
}

// Lookup 返回某个 Minecraft 版本的固定能力。ok=false 表示这是快照未知的新版本，
// 调用方不得据此禁用加载器按钮，应按“待确认”处理。
func Lookup(minecraftVersion string) (VersionCapability, bool) {
	version, exists := embedded.Versions[minecraftVersion]
	if !exists {
		return VersionCapability{}, false
	}
	result := VersionCapability{
		Loaders: append([]string{}, version.Loaders...),
	}
	if len(version.Blocked) > 0 {
		result.Blocked = make(map[string]string, len(version.Blocked))
		for loader, reason := range version.Blocked {
			result.Blocked[loader] = reason
		}
	}
	return result, true
}

// Supports 返回某已知版本是否标注支持指定加载器。未知版本返回 ok=false。
func Supports(minecraftVersion, loader string) (supported, ok bool) {
	version, exists := Lookup(minecraftVersion)
	if !exists {
		return false, false
	}
	for _, item := range version.Loaders {
		if item == loader {
			return true, true
		}
	}
	return false, true
}
