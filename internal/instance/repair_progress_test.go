package instance

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"example.com/ninevoxel/launcher/internal/download"
)

// TestRepairDoesNotRegressInstallProgressOrTaskID 验证修复成功写入文件/清单后，
// instance.json 仍保持 installed、progress=1 与原来的 installTaskId。
func TestRepairDoesNotRegressInstallProgressOrTaskID(t *testing.T) {
	s, item, libraryRel := setupRepairFixture(t)
	item.InstallationState = "installed"
	item.InstallationProgress = 1
	item.InstallTaskID = "initial-install-task"
	item.VersionID = item.MCVersion
	if err := s.saveLocked(item); err != nil {
		t.Fatal(err)
	}
	stubPrepareForRepair(t, planFor(item.MCVersion, libraryRel))
	oldRunner := repairDownloadRunner
	t.Cleanup(func() { repairDownloadRunner = oldRunner })
	if err := s.materializeInstanceCore(item.ID, item.MCVersion, true); err != nil {
		t.Fatalf("准备实例核心失败: %v", err)
	}
	// 损坏/移除实例 core 中的库文件；数据根缓存仍保留原文件。
	coreFile := filepath.Join(s.root, "instances", item.ID, "core", filepath.FromSlash(libraryRel))
	if err := os.Remove(coreFile); err != nil {
		t.Fatal(err)
	}
	runnerCalls := 0
	repairDownloadRunner = func(s *instanceBackend, _ context.Context, _ string, plan download.TransferPlan, _, _ float64) error {
		runnerCalls++
		for _, planItem := range plan.Items {
			// 模拟下载器只写入数据根缓存；随后修复流程会复制进实例 core。
			target := filepath.Join(s.root, filepath.FromSlash(planItem.TargetRelPath))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(target, []byte("library bytes"), 0o644); err != nil {
				return err
			}
		}
		return nil
	}

	report, err := s.repairInstance(context.Background(), item.ID, nil)
	if err != nil || report.NeedsReinstall {
		t.Fatalf("修复应成功: %+v err=%v", report, err)
	}
	if runnerCalls != 1 || report.Repaired == 0 {
		t.Fatalf("应执行一次修复下载并恢复文件: calls=%d report=%+v", runnerCalls, report)
	}
	// 读取磁盘上的 instance.json，而不是仅查询内存返回值。
	raw, readErr := os.ReadFile(filepath.Join(s.root, "instances", item.ID, "instance.json"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	var persisted instanceManifest
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.InstallationState != "installed" || persisted.InstallationProgress != 1 {
		t.Fatalf("修复后安装状态/进度被改写: state=%q progress=%v", persisted.InstallationState, persisted.InstallationProgress)
	}
	if persisted.InstallTaskID != "initial-install-task" {
		t.Fatalf("修复不应替换 installTaskId，实际 %q", persisted.InstallTaskID)
	}
	if persisted.InstallationError != "" {
		t.Fatalf("修复不应写入安装错误: %q", persisted.InstallationError)
	}
}
