package instance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/launch"
	"example.com/ninevoxel/launcher/internal/loader"
)

// TestCreateInstanceInitializesIndependentCoreDirectories 验证新建实例默认
// 拥有自己完整的 core 目录骨架。
func TestCreateInstanceInitializesIndependentCoreDirectories(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("独立核心"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"versions", "loaders", "libraries", "assets", "core-index"} {
		path := filepath.Join(s.root, "instances", item.ID, "core", sub)
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("实例核心子目录 %s 未创建: %v", sub, statErr)
		}
	}
}

// TestDeleteInstanceOnlyAffectsOwnDirectory 验证删除 A 不会触碰 B 的 core 与
// .minecraft 数据。
func TestDeleteInstanceOnlyAffectsOwnDirectory(t *testing.T) {
	s := testService(t)
	a, err := s.CreateInstance(testConfig("实例A"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateInstance(testConfig("实例B"))
	if err != nil {
		t.Fatal(err)
	}
	// 在 B 自己的 core 与 .minecraft 写入可识别内容。
	fixtureWrite(t, filepath.Join(s.root, "instances", b.ID, "core", "libraries", "b.jar"), []byte("b-core"))
	fixtureWrite(t, filepath.Join(s.root, "instances", b.ID, ".minecraft", "mods", "b.jar"), []byte("b-mod"))
	fixtureWrite(t, filepath.Join(s.root, "instances", b.ID, ".minecraft", "saves", "world", "level.dat"), []byte("b-save"))

	if _, err := s.DeleteInstance(IDRequest{InstanceID: a.ID}); err != nil {
		t.Fatalf("删除实例 A 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.root, "instances", a.ID)); !os.IsNotExist(err) {
		t.Fatalf("实例 A 目录应被移走: %v", err)
	}
	for _, rel := range []string{
		filepath.Join("instances", b.ID, "core", "libraries", "b.jar"),
		filepath.Join("instances", b.ID, ".minecraft", "mods", "b.jar"),
		filepath.Join("instances", b.ID, ".minecraft", "saves", "world", "level.dat"),
	} {
		if _, statErr := os.Stat(filepath.Join(s.root, rel)); statErr != nil {
			t.Fatalf("实例 B 的数据被误删 %s: %v", rel, statErr)
		}
	}
}

// TestRepairOnlyAffectsCurrentInstanceCore 验证修复 A 的实例核心不会改动 B。
func TestRepairOnlyAffectsCurrentInstanceCore(t *testing.T) {
	s, a, libraryRel := setupRepairFixture(t)
	versionID := a.MCVersion
	if err := s.ensureInstanceCoreMaterialized(a.ID, versionID); err != nil {
		t.Fatalf("物化 A 核心失败: %v", err)
	}

	b, err := s.CreateInstance(testConfig("修复对照B"))
	if err != nil {
		t.Fatal(err)
	}
	// 为 B 物化同版本实例核心（从下载缓存复制），并标记已安装。
	if err := s.materializeInstanceCore(b.ID, versionID, false); err != nil {
		t.Fatalf("物化 B 核心失败: %v", err)
	}
	b.VersionID = versionID
	b.InstallationState = "installed"
	if err := s.saveLocked(b); err != nil {
		t.Fatal(err)
	}

	// 破坏 A 的实例核心文件（只改 A 的 core）。
	aCoreFile := filepath.Join(s.root, "instances", a.ID, "core", filepath.FromSlash(libraryRel))
	if err := os.Remove(aCoreFile); err != nil {
		t.Fatalf("删除 A 实例核心文件失败: %v", err)
	}
	bCoreFile := filepath.Join(s.root, "instances", b.ID, "core", filepath.FromSlash(libraryRel))
	bBefore, err := os.ReadFile(bCoreFile)
	if err != nil {
		t.Fatalf("读取 B 实例核心文件失败: %v", err)
	}

	verifyA, err := s.VerifyInstance(VerifyInstanceRequest{InstanceID: a.ID})
	if err != nil || verifyA.Complete || verifyA.ProblemCount == 0 {
		t.Fatalf("A 应报告核心不完整: %+v %v", verifyA, err)
	}
	verifyB, err := s.VerifyInstance(VerifyInstanceRequest{InstanceID: b.ID})
	if err != nil || !verifyB.Complete {
		t.Fatalf("B 应保持完整: %+v %v", verifyB, err)
	}

	stubPrepareForRepair(t, planFor(versionID, libraryRel))
	run, calls := fakePlanRunner(t, s.root, "library bytes")
	report, repairErr := s.repairWithRunner(t.Context(), a.ID, nil, run)
	if repairErr != nil || report.NeedsReinstall {
		t.Fatalf("修复 A 失败: %+v %v", report, repairErr)
	}
	if len(*calls) != 1 {
		t.Fatalf("应只下载 A 缺失的 1 个文件，实际 %d", len(*calls))
	}
	if _, statErr := os.Stat(aCoreFile); statErr != nil {
		t.Fatalf("A 的实例核心未恢复: %v", statErr)
	}
	bAfter, err := os.ReadFile(bCoreFile)
	if err != nil {
		t.Fatalf("读取 B 实例核心文件失败: %v", err)
	}
	if string(bAfter) != string(bBefore) {
		t.Fatal("修复 A 不应改写 B 的实例核心文件")
	}
}

// TestInstanceWriteGuardRejectsRunningAndStopping 验证运行中/stopping 状态会
// 在任何后端写入口被拒绝（不仅依赖前端禁用按钮）。
func TestInstanceWriteGuardRejectsRunningAndStopping(t *testing.T) {
	for _, state := range []string{"running", "stopping", "starting_process"} {
		t.Run(state, func(t *testing.T) {
			s := testService(t)
			item, err := s.CreateInstance(testConfig("运行保护"))
			if err != nil {
				t.Fatal(err)
			}
			original := launchActiveState
			launchActiveState = func(id string) (string, bool) {
				if id == item.ID {
					return state, true
				}
				return "", false
			}
			t.Cleanup(func() { launchActiveState = original })

			updated := item
			updated.Name = "不应写入"
			if _, err := s.UpdateInstance(UpdateRequest{Config: updated.Config, InstanceID: item.ID}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("UpdateInstance 应拒绝：%v", err)
			}
			if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("InstallInstance 应拒绝：%v", err)
			}
			if _, err := s.DeleteInstance(IDRequest{InstanceID: item.ID}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("DeleteInstance 应拒绝：%v", err)
			}
			if _, err := s.RepairInstanceForUser(RepairInstanceRequest{InstanceID: item.ID}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("RepairInstanceForUser 应拒绝：%v", err)
			}
			if _, err := s.RebuildInstanceCore(IDRequest{InstanceID: item.ID}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("RebuildInstanceCore 应拒绝：%v", err)
			}
			if _, err := s.SaveVersionPatch(SaveVersionPatchRequest{InstanceID: item.ID, Content: "{}"}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("SaveVersionPatch 应拒绝：%v", err)
			}
		})
	}
}

// TestCheckInstanceMutableReturnsClearMessage 验证统一错误文案。
func TestCheckInstanceMutableReturnsClearMessage(t *testing.T) {
	original := launchActiveState
	launchActiveState = func(string) (string, bool) { return "running", true }
	t.Cleanup(func() { launchActiveState = original })
	err := CheckInstanceMutable("inst-00112233445566778899aabbccddeeff")
	if err == nil || err.Error() != "实例正在运行，退出游戏后才能修改内容。" {
		t.Fatalf("错误文案不符: %v", err)
	}
}

// TestMaterializeInstanceCoreCopiesRequiredFiles 验证实例核心由下载缓存按清单
// 复制生成，而不是链接。
func TestMaterializeInstanceCoreCopiesRequiredFiles(t *testing.T) {
	s, item, libraryRel := setupRepairFixture(t)
	if err := s.ensureInstanceCoreMaterialized(item.ID, item.MCVersion); err != nil {
		t.Fatalf("物化实例核心失败: %v", err)
	}
	coreFile := filepath.Join(s.root, "instances", item.ID, "core", filepath.FromSlash(libraryRel))
	info, err := os.Lstat(coreFile)
	if err != nil {
		t.Fatalf("实例核心未生成: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("实例核心文件不应使用符号链接")
	}
	// 修改缓存文件不应影响已复制的实例核心文件。
	cacheFile := filepath.Join(s.root, filepath.FromSlash(libraryRel))
	if err := os.WriteFile(cacheFile, []byte("changed cache"), 0o644); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(coreFile)
	if err != nil || string(content) != "library bytes" {
		t.Fatalf("实例核心应与缓存独立: %q %v", content, err)
	}
}

// TestListInstancesReportsRealContentCounts 验证实例卡片统计来自真实目录扫描。
func TestListInstancesReportsRealContentCounts(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("真实统计"))
	if err != nil {
		t.Fatal(err)
	}
	game, err := s.gameDir(item)
	if err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, filepath.Join(game, "mods", "a.jar"), []byte("a"))
	fixtureWrite(t, filepath.Join(game, "mods", "b.jar.disabled"), []byte("b"))
	fixtureWrite(t, filepath.Join(game, "mods", "notes.txt"), []byte("ignored"))
	fixtureWrite(t, filepath.Join(game, "shaderpacks", "one.zip"), []byte("z"))
	fixtureWrite(t, filepath.Join(game, "resourcepacks", "pack.zip"), []byte("z"))
	fixtureWrite(t, filepath.Join(game, "resourcepacks", "pack2.zip"), []byte("z"))

	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("实例数 = %d", len(list.Items))
	}
	got := list.Items[0]
	if got.ModsCount != 2 || got.ShaderCount != 1 || got.ResourcePackCount != 2 {
		t.Fatalf("内容统计 = mods:%d shaders:%d packs:%d，期望 2/1/2", got.ModsCount, got.ShaderCount, got.ResourcePackCount)
	}
}

// seedInstalledVersion 在下载缓存中写入一个带清单的版本并严格物化到实例 core。
func seedInstalledVersion(t *testing.T, s *instanceBackend, instanceID string, kind loader.Kind, versionID, mcVersion, loaderVersion string) string {
	t.Helper()
	versionDirRel := "versions/" + versionID
	if kind != loader.KindVanilla {
		versionDirRel = "loaders/" + versionID
	}
	jsonRel := versionDirRel + "/" + versionID + ".json"
	libRel := "libraries/com/example/" + versionID + "/lib.jar"
	versionJSON := `{"id":"` + versionID + `"`
	if kind != loader.KindVanilla {
		versionJSON += `,"inheritsFrom":"` + mcVersion + `","mainClass":"example.LoaderMain"`
	} else {
		versionJSON += `,"type":"release","mainClass":"example.Main"`
	}
	versionJSON += `}`
	writeCacheFile(t, s.root, jsonRel, versionJSON)
	writeCacheFile(t, s.root, libRel, "library-"+versionID)
	if kind != loader.KindVanilla {
		// 加载器版本 JSON 继承的原版版本也必须存在于缓存，才能被 manifest 记录。
		vanillaDir := "versions/" + mcVersion
		vanillaJSON := vanillaDir + "/" + mcVersion + ".json"
		if _, statErr := os.Stat(filepath.Join(s.root, filepath.FromSlash(vanillaJSON))); statErr != nil {
			writeCacheFile(t, s.root, vanillaJSON, `{"id":"`+mcVersion+`","type":"release","mainClass":"example.Main"}`)
			writeCacheManifest(t, s.root, mcVersion, vanillaDir, vanillaJSON)
		}
	}
	jsonFile, err := core.NewManifestFile(s.root, jsonRel, core.GroupVersionJSON)
	if err != nil {
		t.Fatal(err)
	}
	libFile, err := core.NewManifestFile(s.root, libRel, core.GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	files := []core.ManifestFile{jsonFile, libFile}
	if kind == loader.KindNeoForge {
		// NeoForge/FML 按 libraryDirectory 坐标查找 universal；该文件不在
		// version.json classpath 中，但隔离核心清单必须显式覆盖它。
		universalRel, valid := neoForgeUniversalLibraryPath(mcVersion, loaderVersion)
		if !valid {
			t.Fatalf("NeoForge universal 路径无效：%s / %s", mcVersion, loaderVersion)
		}
		writeCacheFile(t, s.root, universalRel, "universal-"+versionID)
		universalFile, fileErr := core.NewManifestFile(s.root, universalRel, core.GroupLibrary)
		if fileErr != nil {
			t.Fatal(fileErr)
		}
		files = append(files, universalFile)
	}
	manifest := core.Manifest{
		SchemaVersion: 2,
		Identity:      "test-" + versionID,
		VersionID:     versionID,
		VersionDir:    versionDirRel,
		LoaderKind:    string(kind),
		LoaderVersion: loaderVersion,
		MCVersion:     mcVersion,
		InstalledAtMs: 1,
		Files:         files,
	}
	if err := core.WriteManifest(s.root, manifest); err != nil {
		t.Fatal(err)
	}
	if err := s.materializeInstanceCore(instanceID, versionID, true); err != nil {
		t.Fatalf("物化实例 %s 版本 %s 失败: %v", instanceID, versionID, err)
	}
	return libRel
}

func writeCacheFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func markInstanceInstalledWithLoader(t *testing.T, s *instanceBackend, item Instance, loaderKind, loaderVersion, versionID string) Instance {
	t.Helper()
	item.Loader = loaderKind
	item.LoaderVersion = loaderVersion
	item.VersionID = versionID
	item.InstallationState = "installed"
	item.InstallationProgress = 1
	if err := s.saveLocked(item); err != nil {
		t.Fatal(err)
	}
	return item
}

// TestInstanceABEndToEndIsolation 是 P0 集成测试：A（1.21.1 + Fabric）与
// B（1.20.1 + NeoForge）各自安装独立核心和模组；损坏并修复 A 不影响 B；
// 删除 A 后 B 的 core、mods、saves、config 仍完整。
func TestInstanceABEndToEndIsolation(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	a, err := s.CreateInstance(testConfig("实例A"))
	if err != nil {
		t.Fatal(err)
	}
	bConfig := testConfig("实例B")
	bConfig.MCVersion = "1.20.1"
	b, err := s.CreateInstance(bConfig)
	if err != nil {
		t.Fatal(err)
	}

	fabricLoaderID, err := loader.VersionID(loader.KindFabric, "1.21.1", "0.16.14")
	if err != nil {
		t.Fatal(err)
	}
	neoLoaderID, err := loader.VersionID(loader.KindNeoForge, "1.20.1", "47.1.106")
	if err != nil {
		t.Fatal(err)
	}
	// 先安装各实例的原版版本，再安装加载器（真实安装顺序）。
	seedInstalledVersion(t, s, a.ID, loader.KindVanilla, "1.21.1", "1.21.1", "")
	seedInstalledVersion(t, s, b.ID, loader.KindVanilla, "1.20.1", "1.20.1", "")
	aLibRel := seedInstalledVersion(t, s, a.ID, loader.KindFabric, fabricLoaderID, "1.21.1", "0.16.14")
	bLibRel := seedInstalledVersion(t, s, b.ID, loader.KindNeoForge, neoLoaderID, "1.20.1", "47.1.106")
	a = markInstanceInstalledWithLoader(t, s, a, "fabric", "0.16.14", fabricLoaderID)
	b = markInstanceInstalledWithLoader(t, s, b, "neoforge", "47.1.106", neoLoaderID)

	// A/B 各安装一个模组，并写入各自的存档与配置。
	aGame, err := s.gameDir(a)
	if err != nil {
		t.Fatal(err)
	}
	bGame, err := s.gameDir(b)
	if err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, filepath.Join(aGame, "mods", "mod-a.jar"), []byte("mod-a"))
	fixtureWrite(t, filepath.Join(bGame, "mods", "mod-b.jar"), []byte("mod-b"))
	fixtureWrite(t, filepath.Join(bGame, "saves", "world", "level.dat"), []byte("b-world"))
	fixtureWrite(t, filepath.Join(bGame, "config", "b.toml"), []byte("b-config"))

	// 核心文件路径完全分离：两实例各自 core 中只有自己的版本。
	aCore := filepath.Join(s.root, "instances", a.ID, "core")
	bCore := filepath.Join(s.root, "instances", b.ID, "core")
	if _, statErr := os.Stat(filepath.Join(aCore, "loaders", fabricLoaderID, fabricLoaderID+".json")); statErr != nil {
		t.Fatalf("A core 缺少 Fabric 版本: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(bCore, "loaders", neoLoaderID, neoLoaderID+".json")); statErr != nil {
		t.Fatalf("B core 缺少 NeoForge 版本: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(aCore, "loaders", neoLoaderID)); !os.IsNotExist(statErr) {
		t.Fatalf("A core 不应包含 B 的加载器版本: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(bCore, "loaders", fabricLoaderID)); !os.IsNotExist(statErr) {
		t.Fatalf("B core 不应包含 A 的加载器版本: %v", statErr)
	}

	bManifestPath := filepath.Join(bCore, filepath.FromSlash(filepath.Join("loaders", neoLoaderID, ".nv-core-manifest.json")))
	bManifestBefore, err := os.ReadFile(bManifestPath)
	if err != nil {
		if entries, readErr := os.ReadDir(filepath.Join(bCore, "loaders")); readErr == nil {
			for _, entry := range entries {
				t.Logf("B core loaders entry: %s", entry.Name())
			}
		}
		if entries, readErr := os.ReadDir(filepath.Join(s.root, "instances", b.ID, "core")); readErr == nil {
			for _, entry := range entries {
				t.Logf("B core entry: %s", entry.Name())
			}
		}
		t.Fatalf("读取 B 清单失败: %v", err)
	}
	bLibBefore, err := os.ReadFile(filepath.Join(bCore, filepath.FromSlash(bLibRel)))
	if err != nil {
		t.Fatalf("读取 B 库文件失败: %v", err)
	}

	// 损坏 A 的 library 文件（只影响 A 的 core）。
	aLibPath := filepath.Join(aCore, filepath.FromSlash(aLibRel))
	if err := os.WriteFile(aLibPath, []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	verifyA, err := s.VerifyInstance(VerifyInstanceRequest{InstanceID: a.ID})
	if err != nil || verifyA.Complete || verifyA.ProblemCount == 0 {
		t.Fatalf("A 应报告核心损坏: %+v %v", verifyA, err)
	}
	verifyB, err := s.VerifyInstance(VerifyInstanceRequest{InstanceID: b.ID})
	if err != nil || !verifyB.Complete {
		t.Fatalf("B 在 A 损坏后应保持完整: %+v %v", verifyB, err)
	}

	// 修复 A：模拟下载器把缓存库文件恢复，修复流程应只写入 A 的实例 core。
	stubPrepareForRepair(t, planFor("1.21.1", aLibRel))
	repairedContent := "library-" + fabricLoaderID
	run, calls := fakePlanRunner(t, s.root, repairedContent)
	report, repairErr := s.repairWithRunner(context.Background(), a.ID, nil, run)
	if repairErr != nil || report.NeedsReinstall {
		t.Fatalf("修复 A 失败: %+v %v", report, repairErr)
	}
	if len(*calls) != 1 || (*calls)[0].Items[0].TargetRelPath != aLibRel {
		t.Fatalf("修复应只请求 A 缺失/损坏的那一个文件: %+v", *calls)
	}
	repairedBody, err := os.ReadFile(aLibPath)
	if err != nil || string(repairedBody) != repairedContent {
		t.Fatalf("A 实例核心库未恢复: %q %v", repairedBody, err)
	}
	verifyAAfter, err := s.VerifyInstance(VerifyInstanceRequest{InstanceID: a.ID})
	if err != nil || !verifyAAfter.Complete {
		t.Fatalf("修复后 A 应完整: %+v %v", verifyAAfter, err)
	}
	// B 的 manifest、库文件和启动配置完全未变化。
	bManifestAfter, _ := os.ReadFile(bManifestPath)
	if string(bManifestAfter) != string(bManifestBefore) {
		t.Fatal("修复 A 改写了 B 的实例清单")
	}
	bLibAfter, _ := os.ReadFile(filepath.Join(bCore, filepath.FromSlash(bLibRel)))
	if string(bLibAfter) != string(bLibBefore) {
		t.Fatal("修复 A 改写了 B 的实例核心库文件")
	}
	bConfigNow, configErr := ResolveLaunchConfig(b.ID)
	if configErr != nil || bConfigNow.CoreDirectory != bCore || !bConfigNow.Installed || bConfigNow.MCVersion != neoLoaderID {
		t.Fatalf("修复 A 后 B 启动配置异常: %+v %v", bConfigNow, configErr)
	}

	// 删除 A：只移走 A 自己的目录；B 的 core、mods、saves、config 仍在。
	if _, err := s.DeleteInstance(IDRequest{InstanceID: a.ID}); err != nil {
		t.Fatalf("删除 A 失败: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(s.root, "instances", a.ID)); !os.IsNotExist(statErr) {
		t.Fatalf("A 目录应被移走: %v", statErr)
	}
	for _, path := range []string{
		filepath.Join(bCore, "loaders", neoLoaderID, neoLoaderID+".json"),
		bManifestPath,
		filepath.Join(bCore, filepath.FromSlash(bLibRel)),
		filepath.Join(bGame, "mods", "mod-b.jar"),
		filepath.Join(bGame, "saves", "world", "level.dat"),
		filepath.Join(bGame, "config", "b.toml"),
	} {
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("删除 A 影响了 B 的文件 %s: %v", path, statErr)
		}
	}
	if _, statErr := os.Stat(filepath.Join(aCore)); !os.IsNotExist(statErr) {
		t.Fatalf("A 的实例 core 应随 A 一起移走: %v", statErr)
	}
	bManifestFinal, _ := os.ReadFile(bManifestPath)
	if string(bManifestFinal) != string(bManifestBefore) {
		t.Fatal("删除 A 改写了 B 的实例清单")
	}
}

// TestRecordPlaySessionPersistsRealStats 验证游玩统计按 Cmd.Wait 之后的会话
// 记录写入实例清单与索引，重启后仍保留；启动失败（无开始时间）不污染统计。
func TestRecordPlaySessionPersistsRealStats(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("游玩统计"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPlaySession(launch.PlaySessionRecord{
		InstanceID: item.ID, LaunchID: "launch-1", VersionID: item.MCVersion,
		StartedAtMs: 1_700_000_000_000, EndedAtMs: 1_700_000_125_000, PlayTimeSeconds: 125,
		Outcome: launch.OutcomeCrashed, ExitCode: 1, HasExitCode: true,
	}); err != nil {
		t.Fatalf("记录异常结束会话失败: %v", err)
	}
	got, err := s.getLocked(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastPlayedMS != 1_700_000_000_000 || got.PlayTimeSeconds != 125 || got.LastOutcome != launch.OutcomeCrashed {
		t.Fatalf("首次会话统计不符: %+v", got)
	}
	// 强制终止：Outcome 仍是用户停止，但 StopResult=killed 应区分为 force_killed。
	if err := s.RecordPlaySession(launch.PlaySessionRecord{
		InstanceID: item.ID, StartedAtMs: 1_700_001_000_000, EndedAtMs: 1_700_001_004_000, PlayTimeSeconds: 4,
		Outcome: launch.OutcomeStoppedByUser, StopReason: launch.StopReasonUserRequested, StopResult: launch.StopResultKilled,
	}); err != nil {
		t.Fatal(err)
	}
	// 启动失败（StartedAtMs=0）应被忽略。
	if err := s.RecordPlaySession(launch.PlaySessionRecord{InstanceID: item.ID, Outcome: "startup_failed"}); err != nil {
		t.Fatalf("忽略启动失败记录不应报错: %v", err)
	}
	// 重启实例服务后从 instance.json 重新对账，统计应保持。
	reopened := &instanceBackend{root: s.root}
	t.Cleanup(func() { _ = reopened.ServiceShutdown() })
	list, err := reopened.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("实例数 = %d", len(list.Items))
	}
	persisted := list.Items[0]
	if persisted.LastPlayedMS != 1_700_001_000_000 || persisted.PlayTimeSeconds != 129 || persisted.LastOutcome != "force_killed" {
		t.Fatalf("重启后统计不符: %+v", persisted)
	}
}

// TestPreviewInstanceCoreSpaceReportsNeedAvailableShortfallAndExtraCopy 验证
// 重建前空间预估返回用户界面需要展示的四项数据，且不修改实例核心。
func TestPreviewInstanceCoreSpaceReportsNeedAvailableShortfallAndExtraCopy(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("空间预估"))
	if err != nil {
		t.Fatal(err)
	}
	seedInstalledVersion(t, s, item.ID, loader.KindVanilla, item.MCVersion, item.MCVersion, "")
	item.VersionID = item.MCVersion
	item.InstallationState = "installed"
	if err := s.saveLocked(item); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewInstanceCoreSpace(IDRequest{InstanceID: item.ID})
	if err != nil {
		t.Fatalf("空间预估失败: %v", err)
	}
	if !preview.Sufficient || preview.NeedBytes <= 0 || preview.AvailableBytes <= 0 || preview.ShortfallBytes != 0 {
		t.Fatalf("空间预估字段不完整: %+v", preview)
	}
	if preview.ExtraCacheBytes <= 0 || preview.ExtraCacheBytes != preview.NeedBytes-preview.MarginBytes {
		t.Fatalf("应说明独立 core 额外副本开销: %+v", preview)
	}
	// 预估只读：清单仍在。
	if _, err := os.Stat(filepath.Join(s.root, "instances", item.ID, "core", "versions", item.MCVersion, ".nv-core-manifest.json")); err != nil {
		t.Fatalf("空间预估不应删除实例核心清单: %v", err)
	}
}
