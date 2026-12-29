package instance

import (
	"context"
	"os"
	"sync"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
)

func TestAbnormalLaunchMarkerTriggersFullVerifyOnce(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, _ := setupLargeCoreInstance(t, s, "异常退出后全量校验", 4)
	previousService := defaultInstanceService
	defaultInstanceService = s
	t.Cleanup(func() { defaultInstanceService = previousService })

	var mu sync.Mutex
	var levels []core.VerifyLevel
	originalVerify := verifyCoreWithSnapshot
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		mu.Lock()
		levels = append(levels, level)
		mu.Unlock()
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	MarkInstanceLaunchAbnormal(item.ID)
	if _, err := ResolveLaunchConfigForStart(item.ID); err != nil {
		t.Fatalf("异常标记后的启动解析失败: %v", err)
	}
	mu.Lock()
	first := append([]core.VerifyLevel(nil), levels...)
	levels = nil
	mu.Unlock()
	if len(first) == 0 || first[0] != core.VerifyFull {
		t.Fatalf("异常退出后的首次启动应执行完整校验，实际 %v", first)
	}
	// 标记已被消费，下一次启动恢复轻量校验。
	if _, err := ResolveLaunchConfigForStart(item.ID); err != nil {
		t.Fatalf("第二次启动解析失败: %v", err)
	}
	mu.Lock()
	second := append([]core.VerifyLevel(nil), levels...)
	mu.Unlock()
	if len(second) == 0 || second[0] != core.VerifyFast {
		t.Fatalf("正常启动应恢复存在性/大小检查，实际 %v", second)
	}
}

func TestLaunchSkipsAbnormalMarkerWhenFileCheckDisabled(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, _ := setupLargeCoreInstance(t, s, "关闭启动前检查", 2)
	previousService := defaultInstanceService
	defaultInstanceService = s
	t.Cleanup(func() { defaultInstanceService = previousService })
	originalSetting := settingBoolForLaunch
	settingBoolForLaunch = func(key string, fallback bool) bool {
		if key == "launch.skipFileCheck" {
			return true
		}
		return fallback
	}
	t.Cleanup(func() { settingBoolForLaunch = originalSetting })

	MarkInstanceLaunchAbnormal(item.ID)
	if _, err := ResolveLaunchConfigForStart(item.ID); err != nil {
		t.Fatalf("跳过文件检查时启动解析失败: %v", err)
	}
	// 跳过检查时不应消费异常标记，便于用户重新开启检查后补做完整校验。
	marker, err := launchAbnormalMarkerPath(s.root, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("跳过检查时不应删除异常标记: %v", statErr)
	}
}
