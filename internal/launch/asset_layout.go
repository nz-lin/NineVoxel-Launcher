package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// gameAssetsDirectory 返回 `${game_assets}` 应指向的旧版资源目录。
//
// 1.6.4 的 legacy 索引声明 virtual=true，资源按逻辑名组装在核心的
// assets/virtual/<indexId>；1.5.2/1.4.7 的 pre-1.6 索引声明
// map_to_resources=true，游戏会从实例游戏目录的 resources 读取素材。
// 现代 objects 布局与索引不可读时维持原行为：指向核心 assets 根。
// 这里只读索引文件，不创建目录、不写盘。
func gameAssetsDirectory(gameRoot, resourceRoot, indexID string) string {
	defaultDir := joinGamePath(resourceRoot, dirAssets)
	id := strings.TrimSpace(indexID)
	if id == "" {
		return defaultDir
	}
	relIndex, appErr := artifact.AssetIndexRelPath(id)
	if appErr != nil {
		return defaultDir
	}
	raw, readErr := os.ReadFile(filepath.Join(resourceRoot, filepath.FromSlash(relIndex)))
	if readErr != nil {
		return defaultDir
	}
	var document struct {
		Virtual        bool `json:"virtual"`
		MapToResources bool `json:"map_to_resources"`
	}
	if json.Unmarshal(raw, &document) != nil {
		return defaultDir
	}
	if document.MapToResources {
		return joinGamePath(gameRoot, "resources")
	}
	if document.Virtual {
		relVirtual := "assets/virtual/" + id
		normalized, pathErr := artifact.ValidateRelativePath(relVirtual)
		if pathErr == nil && normalized == relVirtual {
			return joinGamePath(resourceRoot, relVirtual)
		}
	}
	return defaultDir
}
