package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInheritedLoaderClientJarTargetsParentVersion 验证 Fabric/Quilt 这类只声明
// inheritsFrom 的版本，其 Mojang 客户端 JAR 目标必须是父原版版本目录
// versions/<mc>/<mc>.jar，而不是把客户端 JAR 放进 loaders/<loader>/ 目录。
func TestInheritedLoaderClientJarTargetsParentVersion(t *testing.T) {
	root := setupTestDataRoot(t)
	writeVersionMetadata(t, root, "1.21.1", minimalVersionDocument("1.21.1"))
	loaderID := "fabric-loader-0.20.1-1.21.1"
	loaderDocument := map[string]any{
		"id":           loaderID,
		"inheritsFrom": "1.21.1",
		"mainClass":    "net.fabricmc.loader.impl.launch.knot.KnotClient",
		"arguments":    map[string]any{"game": []any{}, "jvm": []any{}},
		"libraries":    []any{},
	}
	encoded, err := json.Marshal(loaderDocument)
	if err != nil {
		t.Fatal(err)
	}
	loaderDir := filepath.Join(root, "loaders", loaderID)
	if err := os.MkdirAll(loaderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loaderDir, loaderID+".json"), encoded, 0o644); err != nil {
		t.Fatal(err)
	}

	merged, _, _, appErr := loadInstallVersion(root, loaderID)
	if appErr != nil {
		t.Fatalf("读取继承版本失败: %v", appErr)
	}
	if merged.ClientJarID != "1.21.1" {
		t.Fatalf("Fabric 客户端 JAR 标识应继承自原版父版本，实际 %q", merged.ClientJarID)
	}
	plan, planErr := buildInstallPlan(root, loaderID)
	if planErr != nil {
		t.Fatalf("构建安装计划失败: %v", planErr)
	}
	client := findPlanArtifact(t, plan, "client", "client/")
	if client.TargetRelPath != "versions/1.21.1/1.21.1.jar" {
		t.Fatalf("客户端 JAR 目标路径 = %q，期望 versions/1.21.1/1.21.1.jar", client.TargetRelPath)
	}
	if client.Version != loaderID {
		t.Fatalf("客户端制品来源版本标识应保持为当前安装版本 %q，实际 %q", loaderID, client.Version)
	}
	for _, artifact := range plan.Artifacts {
		if artifact.Kind == "client" && strings.HasPrefix(artifact.TargetRelPath, "loaders/") {
			t.Fatalf("客户端 JAR 不得下载到加载器版本目录: %+v", artifact)
		}
	}
}
