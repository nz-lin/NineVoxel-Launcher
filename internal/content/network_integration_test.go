package content

import (
	"crypto/sha512"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNetworkModrinthInstallRealProject 是可选的联网冒烟测试，默认跳过。
//
// 运行方式：设置 NINEVOXEL_CONTENT_NETWORK_TEST=1 后执行
// `go test ./internal/content -run TestNetworkModrinthInstallRealProject -count=1 -v`。
// 它会在临时实例里真实解析 Modrinth 上 Iris Shaders 的当前兼容版本及必需依赖，
// 校验下载文件的 SHA-512，确认不是只对伪造 HTTP 响应有效。
func TestNetworkModrinthInstallRealProject(t *testing.T) {
	if os.Getenv("NINEVOXEL_CONTENT_NETWORK_TEST") != "1" {
		t.Skip("设置 NINEVOXEL_CONTENT_NETWORK_TEST=1 才会访问真实 Modrinth API 与 CDN")
	}
	fx := newInstanceFixture(t, "1.21.1", "fabric")

	shaderSearch, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindShader, Category: "atmosphere", Limit: 5})
	if err != nil {
		t.Fatalf("real shader search: %v", err)
	}
	if len(shaderSearch.Hits) == 0 {
		t.Fatal("real shader search returned no hits")
	}
	for _, hit := range shaderSearch.Hits {
		if !hit.Compatible || hit.ProjectType != "shader" {
			t.Fatalf("unexpected shader search hit: %#v", hit)
		}
	}

	result, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "iris"})
	if err != nil {
		t.Fatalf("real InstallProject(iris): %v", err)
	}
	if len(result.Files) < 2 {
		t.Fatalf("expected Iris and at least one required dependency, got %#v", result.Files)
	}
	hasRequired := false
	hasRoot := false
	paths, _ := fx.service.resolveInstance(testInstanceID)
	index, indexErr := readContentIndex(paths.IndexFile)
	if indexErr != nil {
		t.Fatalf("read real index: %v", indexErr)
	}
	if len(index.Files) != len(result.Files) {
		t.Fatalf("index has %d records but install wrote %d files", len(index.Files), len(result.Files))
	}
	for _, file := range result.Files {
		hasRequired = hasRequired || file.Required
		hasRoot = hasRoot || !file.Required
		if file.Required {
			continue
		}
		content, readErr := os.ReadFile(filepath.Join(fx.gameDir, "mods", file.FileName))
		if readErr != nil || len(content) == 0 {
			t.Fatalf("root mod file missing: %s err=%v", file.FileName, readErr)
		}
		sum := sha512.Sum512(content)
		digest := hex.EncodeToString(sum[:])
		record, exists := index.Files[indexKey(KindMod, file.FileName)]
		if !exists || strings.ToLower(record.SHA512) != digest {
			t.Fatalf("installed root file digest mismatch: %#v", record)
		}
	}
	if !hasRequired || !hasRoot {
		t.Fatalf("expected both required dependency and root files, got %#v", result.Files)
	}
	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil || len(content.Mods) != len(result.Files) {
		t.Fatalf("real scan after install: mods=%d err=%v", len(content.Mods), err)
	}
	t.Logf("installed real Modrinth project Iris with %d files: %+v", len(result.Files), result.Files)
}
