package settings

import (
	"context"
	"path/filepath"
	"testing"
)

// TestLaunchSettingsPersistInSQLiteAndNormalize 验证新增的启动设置项可以写入
// SQLite 并在重新打开存储后恢复为归一化快照值；越界/非法值在 Go 边界被拒绝。
func TestLaunchSettingsPersistInSQLiteAndNormalize(t *testing.T) {
	changes := map[string]any{
		KeyLaunchMinMemoryMb:      3072,
		KeyLaunchAutoDownloadJava: true,
		KeyLaunchJVMPreset:        "zgc",
		KeyLaunchFullscreen:       true,
		KeyLaunchResolutionWidth:  1600,
		KeyLaunchResolutionHeight: 900,
		KeyLaunchCloseOnLaunch:    true,
	}
	for key, value := range changes {
		if err := ValidateChange(key, value); err != nil {
			t.Fatalf("合法设置 %s 被拒绝: %v", key, err)
		}
	}
	// 非法值必须在持久化前被拒绝。
	if err := ValidateChange(KeyLaunchJVMPreset, "unknown-preset"); err == nil {
		t.Fatal("未知 JVM 预设应被拒绝")
	}
	if err := ValidateChange(KeyLaunchResolutionWidth, 100); err == nil {
		t.Fatal("过小分辨率应被拒绝")
	}
	if err := ValidateChange(KeyLaunchResolutionHeight, 99999); err == nil {
		t.Fatal("过大分辨率应被拒绝")
	}

	dbPath := filepath.Join(t.TempDir(), "db", "app.db")
	store, err := OpenSQLiteStoreAt(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("打开设置存储失败: %v", err)
	}
	if err := store.Save(context.Background(), changes, 1000); err != nil {
		t.Fatalf("保存设置失败: %v", err)
	}
	_ = store.Close()

	reopened, err := OpenSQLiteStoreAt(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("重新打开设置存储失败: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	values, err := reopened.Load(context.Background())
	if err != nil {
		t.Fatalf("读取设置失败: %v", err)
	}
	normalized := NormalizeSnapshot(values)
	for key, expected := range changes {
		if normalized[key] != expected {
			t.Fatalf("重启后设置 %s = %v，期望 %v", key, normalized[key], expected)
		}
	}
	// NormalizeSnapshot 对缺失字段给出保守默认值。
	defaults := NormalizeSnapshot(map[string]any{})
	if defaults[KeyLaunchMinMemoryMb] != 2048 || defaults[KeyLaunchJVMPreset] != "standard" ||
		defaults[KeyLaunchAutoDownloadJava] != false || defaults[KeyLaunchCloseOnLaunch] != false ||
		defaults[KeyLaunchResolutionWidth] != 854 || defaults[KeyLaunchResolutionHeight] != 480 ||
		defaults[KeyLaunchFullscreen] != false ||
		defaults[KeyLaunchInGameOverlay] != false || defaults[KeyLaunchInGameOverlayAcknowledged] != false {
		t.Fatalf("默认设置快照不符: %+v", defaults)
	}
}

// TestBuildSnapshotCarriesLaunchSettings 验证设置服务快照真实回显新增字段，
// 而不是由前端用本地默认值伪装。
func TestBuildSnapshotCarriesLaunchSettings(t *testing.T) {
	service := &Service{
		enabled: true,
		snapshot: map[string]any{
			KeyLaunchMinMemoryMb:               3072,
			KeyLaunchAutoDownloadJava:          true,
			KeyLaunchJVMPreset:                 "zgc",
			KeyLaunchFullscreen:                true,
			KeyLaunchResolutionWidth:           1600,
			KeyLaunchResolutionHeight:          900,
			KeyLaunchCloseOnLaunch:             true,
			KeyLaunchInGameOverlay:             true,
			KeyLaunchInGameOverlayAcknowledged: true,
		},
	}
	snapshot := service.buildSnapshotLocked()
	if snapshot.LaunchMinMemoryMb != 3072 || !snapshot.LaunchAutoDownloadJava || snapshot.LaunchJVMPreset != "zgc" ||
		!snapshot.LaunchFullscreen || snapshot.LaunchResolutionWidth != 1600 || snapshot.LaunchResolutionHeight != 900 ||
		!snapshot.LaunchCloseOnLaunch || !snapshot.LaunchInGameOverlay || !snapshot.LaunchInGameOverlayAcknowledged {
		t.Fatalf("设置快照未回显新字段: %+v", snapshot)
	}
	if snapshot.SettingsNavMode != SettingsNavTabs {
		t.Fatalf("缺失 settingsNavMode 时应回退默认顶部页签，实际 %q", snapshot.SettingsNavMode)
	}
}

func TestSettingsNavModeValidation(t *testing.T) {
	for _, mode := range []string{SettingsNavTabs, SettingsNavSidebar} {
		if err := ValidateChange(KeyAppearanceSettingsNavMode, mode); err != nil {
			t.Fatalf("合法导航模式 %q 被拒绝: %v", mode, err)
		}
	}
	for _, bad := range []any{"left", "", true} {
		if err := ValidateChange(KeyAppearanceSettingsNavMode, bad); err == nil {
			t.Fatalf("非法导航模式 %v 未被拒绝", bad)
		}
	}
}
