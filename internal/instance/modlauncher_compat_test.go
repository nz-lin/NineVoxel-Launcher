package instance

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/launch"
)

func TestEnsureForgeModLauncherCompatibilityPreparesJar(t *testing.T) {
	root := t.TempDir()
	const instanceID = "inst-0123456789abcdef0123456789abcdef"
	const versionID = "1.16.4-forge-35.1.37"
	s := &InstanceService{root: root}

	coreRoot := filepath.Join(root, "instances", instanceID, "core")
	versionDir := filepath.Join(coreRoot, "loaders", versionID)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	versionJSON := `{"id":"` + versionID + `","type":"release","mainClass":"cpw.mods.modlauncher.Launcher","libraries":[{"name":"cpw.mods:modlauncher:8.0.9"}]}`
	if err := os.WriteFile(filepath.Join(versionDir, versionID+".json"), []byte(versionJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := core.Manifest{
		SchemaVersion: 2,
		Identity:      "forge:1.16.4:35.1.37",
		VersionID:     versionID,
		VersionDir:    "loaders/" + versionID,
	}
	if err := core.WriteManifest(coreRoot, manifest); err != nil {
		t.Fatal(err)
	}

	oldRunner := repairDownloadRunner
	t.Cleanup(func() { repairDownloadRunner = oldRunner })
	planned := false
	repairDownloadRunner = func(s *InstanceService, _ context.Context, id string, plan download.TransferPlan, _, _ float64) error {
		planned = true
		if id != instanceID || len(plan.Items) != 1 {
			t.Fatalf("兼容下载计划异常：id=%s items=%+v", id, plan.Items)
		}
		item := plan.Items[0]
		if item.SourceURI != launch.ModLauncherCompatURL ||
			item.TargetRelPath != launch.ModLauncherCompatRelativePath ||
			item.ExpectedSHA1 != launch.ModLauncherCompatSHA1 ||
			item.ExpectedSize != launch.ModLauncherCompatSize {
			t.Fatalf("兼容下载项未使用固定 ModLauncher 8.1.3 信息：%+v", item)
		}
		cachePath := filepath.Join(s.root, filepath.FromSlash(item.TargetRelPath))
		if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cachePath, []byte("modlauncher-compat-fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
		return nil
	}

	changed, err := s.ensureForgeModLauncherCompatibility(context.Background(), instanceID, versionID)
	if err != nil {
		t.Fatalf("准备 ModLauncher 兼容文件失败：%v", err)
	}
	if !planned || !changed {
		t.Fatalf("应下载并登记兼容文件：planned=%v changed=%v", planned, changed)
	}
	coreJar := filepath.Join(coreRoot, filepath.FromSlash(launch.ModLauncherCompatRelativePath))
	if _, statErr := os.Stat(coreJar); statErr != nil {
		t.Fatalf("实例核心缺少 ModLauncher 8.1.3：%v", statErr)
	}
	updated, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil || !found {
		t.Fatalf("读取更新后的清单失败：found=%v err=%v", found, readErr)
	}
	listed := false
	for _, file := range updated.Files {
		if file.Path == launch.ModLauncherCompatRelativePath {
			listed = true
			break
		}
	}
	if !listed {
		t.Fatalf("清单未登记 ModLauncher 兼容文件：%+v", updated.Files)
	}
}
