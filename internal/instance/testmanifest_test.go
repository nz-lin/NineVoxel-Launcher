package instance

import (
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
)

// writeCacheManifest 在下载缓存根中为测试版本写出合法安装清单。
//
// 新架构要求实例 core 的清单是完整的唯一判据；测试夹具需要真实清单才能让
// 版本被视为已安装或可迁移。
func writeCacheManifest(t *testing.T, root, versionID, versionDir string, rels ...string) {
	t.Helper()
	files := make([]core.ManifestFile, 0, len(rels))
	for _, rel := range rels {
		group := core.GroupLibrary
		if strings.HasSuffix(strings.ToLower(rel), ".json") {
			group = core.GroupVersionJSON
		}
		file, err := core.NewManifestFile(root, rel, group)
		if err != nil {
			t.Fatalf("构造清单条目 %s 失败: %v", rel, err)
		}
		files = append(files, file)
	}
	manifest := core.Manifest{
		SchemaVersion: 2,
		Identity:      "test-identity-" + versionID,
		VersionID:     versionID,
		VersionDir:    versionDir,
		LoaderKind:    "vanilla",
		MCVersion:     versionID,
		InstalledAtMs: 1,
		Files:         files,
	}
	if err := core.WriteManifest(root, manifest); err != nil {
		t.Fatalf("写入缓存清单失败: %v", err)
	}
}

// writeCoreVersionWithManifest 在缓存根写入版本 JSON 并配套安装清单。
func writeCoreVersionWithManifest(t *testing.T, root, versionID string) {
	t.Helper()
	writeCoreVersion(t, root, versionID)
	writeCacheManifest(t, root, versionID, filepath.ToSlash(filepath.Join("versions", versionID)),
		filepath.ToSlash(filepath.Join("versions", versionID, versionID+".json")))
}

// writeLoaderCoreVersionWithManifest 在缓存根写入加载器版本 JSON 并配套安装清单。
func writeLoaderCoreVersionWithManifest(t *testing.T, root, versionID string) {
	t.Helper()
	writeLoaderCoreVersion(t, root, versionID)
	writeCacheManifest(t, root, versionID, filepath.ToSlash(filepath.Join("loaders", versionID)),
		filepath.ToSlash(filepath.Join("loaders", versionID, versionID+".json")))
}
