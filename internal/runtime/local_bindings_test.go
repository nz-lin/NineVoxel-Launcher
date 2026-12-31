package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// stubLocalJavaProbe 替换真实 java -version 探测，只返回测试声明的元数据。
func stubLocalJavaProbe(t *testing.T, infos map[string]JavaVersionInfo) {
	t.Helper()
	previous := probeJavaForLocalBinding
	probeJavaForLocalBinding = func(path string) (JavaVersionInfo, *AppError) {
		info, ok := infos[filepath.Clean(path)]
		if !ok {
			return JavaVersionInfo{}, newExternalError(ErrorCodeProbeNotJava, messageProbeNotFound, false)
		}
		return info, nil
	}
	t.Cleanup(func() { probeJavaForLocalBinding = previous })
}

// writeFakeJavaFile 创建仅用于路径存在性检查的普通文件。
func writeFakeJavaFile(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, name, "bin", javaExecutableName())
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建 Java 目录失败：%v", err)
	}
	if err := os.WriteFile(path, []byte("stub"), 0o755); err != nil {
		t.Fatalf("创建 Java 占位文件失败：%v", err)
	}
	return path
}

// TestRegisterMultipleLocalRuntimesCoexist 验证两个本机 Java 可同时绑定、选择和解析。
func TestRegisterMultipleLocalRuntimesCoexist(t *testing.T) {
	_ = newRuntimeInstallFixture(t, nil)
	root := t.TempDir()
	path17 := writeFakeJavaFile(t, root, "jdk17")
	path21 := writeFakeJavaFile(t, root, "jdk21")
	stubLocalJavaProbe(t, map[string]JavaVersionInfo{
		filepath.Clean(path17): {MajorVersion: 17, FullVersion: "17.0.9", Vendor: VendorAdoptium, Arch: currentArch(), Bitness: Bitness64},
		filepath.Clean(path21): {MajorVersion: 21, FullVersion: "21.0.5", Vendor: VendorAdoptium, Arch: currentArch(), Bitness: Bitness64},
	})

	id17, addErr := svc.registerLocalRuntime(path17)
	if addErr != nil {
		t.Fatalf("绑定 Java 17 失败：%s", addErr.Code)
	}
	id21, addErr := svc.registerLocalRuntime(path21)
	if addErr != nil {
		t.Fatalf("绑定 Java 21 失败：%s", addErr.Code)
	}
	if id17 == id21 {
		t.Fatal("不同 Java 不应生成相同 runtimeId")
	}

	list, listErr := svc.listRuntimesWithInstalled()
	if listErr != nil {
		t.Fatalf("读取列表失败：%s", listErr.Code)
	}
	if len(list.Items) != 2 {
		t.Fatalf("绑定后列表条数 = %d，期望 2", len(list.Items))
	}
	if list.SelectedRuntimeID != id17 {
		t.Fatalf("首个本机绑定时应自动成为兜底选中项，实际 %q", list.SelectedRuntimeID)
	}
	for _, id := range []string{id17, id21} {
		if _, _, pathErr := svc.localJavaPath(id); pathErr != nil {
			t.Fatalf("读取路径失败：%s", pathErr.Code)
		}
	}
	resolved17, resolveErr := svc.ResolveRuntimeExecutable(id17)
	if resolveErr != nil || resolved17 != path17 {
		t.Fatalf("解析 Java 17 = %q, %v，期望 %q", resolved17, resolveErr, path17)
	}
	resolved21, resolveErr := svc.ResolveRuntimeExecutable(id21)
	if resolveErr != nil || resolved21 != path21 {
		t.Fatalf("解析 Java 21 = %q, %v，期望 %q", resolved21, resolveErr, path21)
	}

	if _, selectErr := svc.SelectRuntime(SelectRuntimeRequest{RuntimeID: id17}); selectErr != nil {
		t.Fatalf("选中 Java 17 失败：%s", selectErr.Code)
	}
	if _, selectErr := svc.SelectRuntime(SelectRuntimeRequest{RuntimeID: id21}); selectErr != nil {
		t.Fatalf("选中 Java 21 失败：%s", selectErr.Code)
	}
	list, listErr = svc.listRuntimesWithInstalled()
	if listErr != nil {
		t.Fatalf("读取列表失败：%s", listErr.Code)
	}
	if list.SelectedRuntimeID != id21 {
		t.Fatalf("选中项 = %q，期望 %q", list.SelectedRuntimeID, id21)
	}

	// 重复绑定同一路径只刷新记录，不清除另一版本，也不改变当前选中项。
	againID, addErr := svc.registerLocalRuntime(path17)
	if addErr != nil || againID != id17 {
		t.Fatalf("重复绑定同一路径 = %q, %v，期望复用的 %q", againID, addErr, id17)
	}
	list, listErr = svc.listRuntimesWithInstalled()
	if listErr != nil || len(list.Items) != 2 || list.SelectedRuntimeID != id21 {
		t.Fatalf("重复绑定后列表 = %d 项，选中 %q，err=%v", len(list.Items), list.SelectedRuntimeID, listErr)
	}

	// 移除绑定只删除启动器记录，不删除磁盘文件。
	if _, removeErr := svc.UnregisterLocalRuntime(UnregisterLocalRuntimeRequest{RuntimeID: id17}); removeErr != nil {
		t.Fatalf("解绑 Java 17 失败：%s", removeErr.Code)
	}
	if _, statErr := os.Stat(path17); statErr != nil {
		t.Fatalf("解绑不应删除本机 Java 文件：%v", statErr)
	}
	list, listErr = svc.listRuntimesWithInstalled()
	if listErr != nil || len(list.Items) != 1 || list.Items[0].RuntimeID != id21 {
		t.Fatalf("解绑后列表 = %+v，期望仅剩 Java 21", list.Items)
	}
}

// TestReplacingLocalJavaAtSamePathKeepsSelection 验证同一路径升级版本后仍保持选中。
func TestReplacingLocalJavaAtSamePathKeepsSelection(t *testing.T) {
	_ = newRuntimeInstallFixture(t, nil)
	root := t.TempDir()
	path := writeFakeJavaFile(t, root, "jdk")
	infos := map[string]JavaVersionInfo{
		filepath.Clean(path): {MajorVersion: 17, FullVersion: "17.0.9", Vendor: VendorAdoptium, Arch: currentArch(), Bitness: Bitness64},
	}
	stubLocalJavaProbe(t, infos)
	previousID, addErr := svc.registerLocalRuntime(path)
	if addErr != nil {
		t.Fatalf("首次绑定失败：%s", addErr.Code)
	}
	if _, selectErr := svc.SelectRuntime(SelectRuntimeRequest{RuntimeID: previousID}); selectErr != nil {
		t.Fatalf("选中失败：%s", selectErr.Code)
	}

	infos[filepath.Clean(path)] = JavaVersionInfo{
		MajorVersion: 17, FullVersion: "17.0.10", Vendor: VendorAdoptium, Arch: ArchX64, Bitness: Bitness64,
	}
	currentID, addErr := svc.registerLocalRuntime(path)
	if addErr != nil {
		t.Fatalf("刷新绑定失败：%s", addErr.Code)
	}
	if currentID == previousID {
		t.Fatal("版本变化后应生成新的 runtimeId")
	}
	list, listErr := svc.listRuntimesWithInstalled()
	if listErr != nil {
		t.Fatalf("读取列表失败：%s", listErr.Code)
	}
	if len(list.Items) != 1 || list.SelectedRuntimeID != currentID {
		t.Fatalf("刷新后列表 = %d 项，选中 %q；期望 1 项且选中 %q", len(list.Items), list.SelectedRuntimeID, currentID)
	}
}

// TestMigrateLegacyJavaPathImportsOnce 验证旧单一设置迁移为独立绑定并清除旧值。
func TestMigrateLegacyJavaPathImportsOnce(t *testing.T) {
	_ = newRuntimeInstallFixture(t, nil)
	root := t.TempDir()
	path := writeFakeJavaFile(t, root, "legacy-jdk")
	stubLocalJavaProbe(t, map[string]JavaVersionInfo{
		filepath.Clean(path): {MajorVersion: 17, FullVersion: "17.0.9", Vendor: VendorAdoptium, Arch: currentArch(), Bitness: Bitness64},
	})
	if saveErr := svc.saveRuntime(context.Background(), runtimeRow{
		ID: "legacy-local", Kind: SourceLocal, MajorVersion: 17, Selected: true,
		CreatedAtMs: runtimeSelectionNowMs(),
	}); saveErr != nil {
		t.Fatalf("写入旧记录失败：%v", saveErr)
	}
	legacyPath := path
	previousProvider, previousClear := svc.deps.LegacyJavaPath, svc.deps.ClearLegacyJavaPath
	svc.deps.LegacyJavaPath = func() string { return legacyPath }
	svc.deps.ClearLegacyJavaPath = func() error {
		legacyPath = ""
		return nil
	}
	t.Cleanup(func() {
		svc.deps.LegacyJavaPath = previousProvider
		svc.deps.ClearLegacyJavaPath = previousClear
	})

	svc.migrateLegacyLocalRuntime()

	if legacyPath != "" {
		t.Fatal("迁移成功后应清除旧 launch.javaPath 设置")
	}
	list, listErr := svc.listRuntimesWithInstalled()
	if listErr != nil {
		t.Fatalf("读取列表失败：%s", listErr.Code)
	}
	if len(list.Items) != 1 || list.Items[0].Source != SourceLocal {
		t.Fatalf("迁移后列表 = %+v，期望 1 个本机 Java", list.Items)
	}
	if list.SelectedRuntimeID != list.Items[0].RuntimeID {
		t.Fatalf("迁移后选中 = %q，期望 %q", list.SelectedRuntimeID, list.Items[0].RuntimeID)
	}
	if list.Items[0].RuntimeID == "legacy-local" {
		t.Fatal("迁移后应使用含真实路径绑定的新记录")
	}
	if _, _, pathErr := svc.localJavaPath(list.Items[0].RuntimeID); pathErr != nil {
		t.Fatalf("读取迁移后路径失败：%s", pathErr.Code)
	}

	// 第二次运行不应重复导入，也不应重新选中已解绑的版本。
	if _, removeErr := svc.UnregisterLocalRuntime(UnregisterLocalRuntimeRequest{RuntimeID: list.Items[0].RuntimeID}); removeErr != nil {
		t.Fatalf("移除迁移项失败：%s", removeErr.Code)
	}
	svc.migrateLegacyLocalRuntime()
	list, listErr = svc.listRuntimesWithInstalled()
	if listErr != nil || len(list.Items) != 0 {
		t.Fatalf("清除旧设置后不应重复导入，实际 %+v, err=%v", list.Items, listErr)
	}
}
