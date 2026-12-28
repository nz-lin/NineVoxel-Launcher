package instance

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
)

// writeVersionJSONAt 在核心中写入版本 JSON。
func writeVersionJSONAt(t *testing.T, root, versionID string, body string) string {
	t.Helper()
	rel := "versions/" + versionID + "/" + versionID + ".json"
	fixtureWrite(t, filepath.Join(root, filepath.FromSlash(rel)), []byte(body))
	return rel
}

func writeLoaderVersionJSONAt(t *testing.T, root, versionID, body string) string {
	t.Helper()
	rel := "loaders/" + versionID + "/" + versionID + ".json"
	fixtureWrite(t, filepath.Join(root, filepath.FromSlash(rel)), []byte(body))
	return rel
}

func writePatchedJarWithoutDists(t *testing.T, root, relative string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	fixtureWrite(t, path, nil)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	manifest, err := writer.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = manifest.Write([]byte("Manifest-Version: 1.0\r\nMain-Class: net.minecraft.client.Main\r\n\r\n"))
	classFile, err := writer.Create("net/minecraft/client/Main.class")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = classFile.Write([]byte("patched-class-placeholder"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func patchedJarManifest(t *testing.T, path string) string {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if entry.Name != "META-INF/MANIFEST.MF" {
			continue
		}
		stream, openErr := entry.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		content, readErr := io.ReadAll(stream)
		_ = stream.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(content)
	}
	t.Fatal("补丁 jar 缺少 MANIFEST.MF")
	return ""
}

// ===== 配方指纹 =====

// TestRecipeFingerprintStablePerLoader 验证同参数得到同指纹。
func TestRecipeFingerprintStablePerLoader(t *testing.T) {
	s := testService(t)
	first := s.recipeFingerprint(loader.KindForge, "26.3", "66.1.0")
	second := s.recipeFingerprint(loader.KindForge, "26.3", "66.1.0")
	if first == "" || first != second {
		t.Fatalf("同参数指纹不一致：%q vs %q", first, second)
	}
}

// TestRecipeFingerprintDiffersByLoader 验证不同加载器产生不同指纹。
//
// 同一 MC 版本下 Forge 与 Fabric 的产物完全不同，指纹必须能区分。
func TestRecipeFingerprintDiffersByLoader(t *testing.T) {
	s := testService(t)
	forge := s.recipeFingerprint(loader.KindForge, "26.3", "66.1.0")
	fabric := s.recipeFingerprint(loader.KindFabric, "26.3", "66.1.0")
	if forge == fabric {
		t.Fatal("不同加载器应产生不同指纹")
	}
}

// ===== 清单写入与读取 =====

// TestWriteAndReadManifest 验证清单写入后可正确读回并通过校验。
func TestWriteAndReadManifest(t *testing.T) {
	s := testService(t)
	jsonRel := writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)
	libRel := writeLibrary(t, s.root, "com/example/lib/1.0/lib-1.0.jar", "library bytes")

	artifacts := installArtifacts{Downloaded: []string{libRel}}
	if err := s.writeCoreManifest(loader.KindVanilla, "26.3", "", "26.3", artifacts); err != nil {
		t.Fatalf("写入清单失败: %v", err)
	}
	_ = jsonRel

	manifest, found, err := core.ReadManifest(s.root, "26.3")
	if err != nil || !found {
		t.Fatalf("读取清单失败: %v %v", found, err)
	}
	if manifest.Identity != "vanilla:26.3" {
		t.Fatalf("身份 = %q", manifest.Identity)
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("文件条目期望 2（版本 JSON + 库），实际 %d", len(manifest.Files))
	}

	report, verifyErr := core.VerifyManifest(s.root, manifest, core.VerifyFull)
	if verifyErr != nil {
		t.Fatalf("校验失败: %v", verifyErr)
	}
	if !report.Complete() {
		t.Fatalf("刚写完的清单应完整：%+v", report)
	}
}

// TestForgeManifestMaterializesInheritedRuntimeLibrary 验证父版本运行库进入加载器
// 清单并被物化到实例核心，即使它不在本次 Forge 下载项里。
func TestForgeManifestMaterializesInheritedRuntimeLibrary(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("Forge 继承库物化"))
	if err != nil {
		t.Fatal(err)
	}
	const versionID = "1.20.1-forge-test"
	writeVersionJSONAt(t, s.root, "1.20.1", `{"id":"1.20.1","libraries":[{"name":"org.example:parent-runtime:1.0","downloads":{"artifact":{"path":"org/example/parent-runtime/1.0/parent-runtime-1.0.jar"}}}]}`)
	fixtureWrite(t, filepath.Join(s.root, "loaders", versionID, versionID+".json"), []byte(`{"id":"1.20.1-forge-test","inheritsFrom":"1.20.1","libraries":[]}`))
	const libraryRel = "libraries/org/example/parent-runtime/1.0/parent-runtime-1.0.jar"
	writeLibrary(t, s.root, strings.TrimPrefix(libraryRel, "libraries/"), "parent runtime")
	if err := s.writeCoreManifest(loader.KindForge, "1.20.1", "47.4.32", versionID, installArtifacts{}); err != nil {
		t.Fatalf("写入 Forge 清单失败：%v", err)
	}
	manifest, found, err := core.ReadManifest(s.root, versionID)
	if err != nil || !found {
		t.Fatalf("读取清单失败：found=%t err=%v", found, err)
	}
	listed := false
	for _, file := range manifest.Files {
		if file.Path == libraryRel && file.Group == core.GroupLibrary {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("父版本运行库未列入 Forge 清单：%+v", manifest.Files)
	}
	if err := s.materializeInstanceCore(item.ID, versionID, true); err != nil {
		t.Fatalf("物化 Forge 实例核心失败：%v", err)
	}
	instanceCore, err := s.instanceCoreRootFor(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	materialized := filepath.Join(instanceCore, filepath.FromSlash(libraryRel))
	if _, err := os.Stat(materialized); err != nil {
		t.Fatalf("父版本运行库未物化：%v", err)
	}
}

func TestInstalledForgeDoesNotReuseManifestMissingCachedRuntimeLibrary(t *testing.T) {
	s := testService(t)
	const versionID = "1.20.1-forge-47.4.32"
	const lib = "org/example/parent-runtime/1.0/parent-runtime-1.0.jar"
	writeVersionJSONAt(t, s.root, "1.20.1", `{"id":"1.20.1","libraries":[{"name":"org.example:parent-runtime:1.0","downloads":{"artifact":{"path":"`+lib+`"}}}]}`)
	fixtureWrite(t, filepath.Join(s.root, "loaders", versionID, versionID+".json"), []byte(`{"id":"1.20.1-forge-47.4.32","inheritsFrom":"1.20.1"}`))
	writeLibrary(t, s.root, lib, "parent runtime")
	if err := s.writeCoreManifest(loader.KindForge, "1.20.1", "47.4.32", versionID, installArtifacts{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.installedVersionID(loader.KindForge, "1.20.1", "47.4.32"); !ok {
		t.Fatal("完整的新清单应当可以复用")
	}
	manifest, found, err := core.ReadManifest(s.root, versionID)
	if err != nil || !found {
		t.Fatalf("读取清单：found=%t err=%v", found, err)
	}
	files := manifest.Files[:0]
	for _, file := range manifest.Files {
		if file.Path != "libraries/"+lib {
			files = append(files, file)
		}
	}
	manifest.Files = files
	if err := core.WriteManifest(s.root, manifest); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.installedVersionID(loader.KindForge, "1.20.1", "47.4.32"); ok {
		t.Fatal("不能因为缓存里有父依赖，就复用仍然漏记该依赖的旧清单")
	}
}

func TestNeoForgeUniversalIsManifestedAndMaterializedAsRuntimeLibrary(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("NeoForge universal 运行库"))
	if err != nil {
		t.Fatal(err)
	}
	const mcVersion = "26.4.1"
	const loaderVersion = "26.4.1.7-beta"
	versionID, err := loader.VersionID(loader.KindNeoForge, mcVersion, loaderVersion)
	if err != nil {
		t.Fatal(err)
	}
	writeVersionJSONAt(t, s.root, mcVersion, `{"id":"26.4.1"}`)
	const universalRel = "libraries/net/neoforged/neoforge/26.4.1.7-beta/neoforge-26.4.1.7-beta-universal.jar"
	writeLoaderVersionJSONAt(t, s.root, versionID, `{"id":"`+versionID+`","inheritsFrom":"26.4.1","libraries":[]}`)
	writeLibrary(t, s.root, strings.TrimPrefix(universalRel, "libraries/"), "neoforge universal runtime")
	if err := s.writeCoreManifest(loader.KindNeoForge, mcVersion, loaderVersion, versionID, installArtifacts{}); err != nil {
		t.Fatalf("写入 NeoForge 清单失败：%v", err)
	}
	manifest, found, err := core.ReadManifest(s.root, versionID)
	if err != nil || !found {
		t.Fatalf("读取清单：found=%t err=%v", found, err)
	}
	listed := false
	for _, file := range manifest.Files {
		if file.Path == universalRel && file.Group == core.GroupLibrary {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("NeoForge universal 未进入运行库清单：%+v", manifest.Files)
	}
	if !manifestCoversRuntimeLibraries(s.root, manifest) {
		t.Fatal("NeoForge 运行时清单应覆盖 universal 主 jar")
	}
	if err := s.materializeInstanceCore(item.ID, versionID, true); err != nil {
		t.Fatalf("NeoForge universal 物化失败：%v", err)
	}
	instanceCore, err := s.instanceCoreRootFor(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(instanceCore, filepath.FromSlash(universalRel))); err != nil {
		t.Fatalf("实例核心缺少 NeoForge universal：%v", err)
	}
	if !instanceCoreVersionInstalled(s.root, item.ID, versionID) {
		t.Fatal("含 NeoForge universal 的新实例核心应通过完整性检查")
	}
}

// TestLegacyNeoForge1201UniversalUsesOfficialCoordinate 覆盖 1.20.1：
// 官方 universal 位于 net.neoforged:forge:1.20.1-<版本>:universal，不能按新版
// net.neoforged:neoforge:<版本> 的路径写入清单或检查完整性。
func TestLegacyNeoForge1201UniversalUsesOfficialCoordinate(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("NeoForge 1.20.1 universal 运行库"))
	if err != nil {
		t.Fatal(err)
	}
	const mcVersion = "1.20.1"
	const loaderVersion = "47.1.106"
	versionID, err := loader.VersionID(loader.KindNeoForge, mcVersion, loaderVersion)
	if err != nil {
		t.Fatal(err)
	}
	writeVersionJSONAt(t, s.root, mcVersion, `{"id":"1.20.1"}`)
	writeLoaderVersionJSONAt(t, s.root, versionID, `{"id":"`+versionID+`","inheritsFrom":"1.20.1","libraries":[]}`)
	const universalRel = "libraries/net/neoforged/forge/1.20.1-47.1.106/forge-1.20.1-47.1.106-universal.jar"
	writeLibrary(t, s.root, strings.TrimPrefix(universalRel, "libraries/"), "legacy neoforge universal runtime")
	if err := s.writeCoreManifest(loader.KindNeoForge, mcVersion, loaderVersion, versionID, installArtifacts{}); err != nil {
		t.Fatalf("写入 1.20.1 NeoForge 清单失败：%v", err)
	}
	manifest, found, err := core.ReadManifest(s.root, versionID)
	if err != nil || !found {
		t.Fatalf("读取清单：found=%t err=%v", found, err)
	}
	listed := false
	for _, file := range manifest.Files {
		if file.Path == universalRel && file.Group == core.GroupLibrary {
			listed = true
		}
		if file.Path == "libraries/net/neoforged/neoforge/47.1.106/neoforge-47.1.106-universal.jar" {
			t.Fatalf("1.20.1 不应使用新版 NeoForge universal 路径：%s", file.Path)
		}
	}
	if !listed || !manifestCoversRuntimeLibraries(s.root, manifest) {
		t.Fatalf("1.20.1 universal 未按官方旧坐标进入清单：%+v", manifest.Files)
	}
	if err := s.materializeInstanceCore(item.ID, versionID, true); err != nil {
		t.Fatalf("NeoForge 1.20.1 universal 物化失败：%v", err)
	}
	instanceCore, err := s.instanceCoreRootFor(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(instanceCore, filepath.FromSlash(universalRel))); err != nil {
		t.Fatalf("实例核心缺少 NeoForge 1.20.1 universal：%v", err)
	}
	if !instanceCoreVersionInstalled(s.root, item.ID, versionID) {
		t.Fatal("含旧坐标 universal 的 NeoForge 1.20.1 核心应通过完整性检查")
	}
}

func TestLegacyNeoForgeManifestMissingUniversalIsUpgradedOnRepair(t *testing.T) {
	s := testService(t)
	restoreLaunchRoot := launchDataRoot
	launchDataRoot = func() (string, *artifact.Error) { return s.root, nil }
	t.Cleanup(func() { launchDataRoot = restoreLaunchRoot })
	item, err := s.CreateInstance(testConfig("旧 NeoForge universal 清单"))
	if err != nil {
		t.Fatal(err)
	}
	const mcVersion = "26.4.1"
	const loaderVersion = "26.4.1.7-beta"
	versionID, err := loader.VersionID(loader.KindNeoForge, mcVersion, loaderVersion)
	if err != nil {
		t.Fatal(err)
	}
	parentJSONRel := writeVersionJSONAt(t, s.root, mcVersion, `{"id":"26.4.1"}`)
	// Mimic the pre-fix NeoForge version JSON: it omits the universal jar even
	// though the file exists in the shared cache and the old manifest is valid.
	loaderJSONRel := writeLoaderVersionJSONAt(t, s.root, versionID, `{"id":"`+versionID+`","inheritsFrom":"26.4.1","libraries":[]}`)
	writeLibrary(t, s.root, "net/neoforged/neoforge/26.4.1.7-beta/neoforge-26.4.1.7-beta-universal.jar", "cached but absent from old manifest")
	const patchedRel = "libraries/net/neoforged/minecraft-client-patched/26.4.1.7-beta/minecraft-client-patched-26.4.1.7-beta.jar"
	writePatchedJarWithoutDists(t, s.root, patchedRel)
	identity, err := core.NewIdentity(core.Kind(loader.KindNeoForge), mcVersion, loaderVersion)
	if err != nil {
		t.Fatal(err)
	}
	versionDir, pathErr := artifact.LoaderVersionDirRel(versionID)
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	legacyManifest, err := buildCoreManifest(s.root, manifestInput{
		VersionID:         versionID,
		VersionDir:        versionDir,
		Identity:          identity.String(),
		LoaderKind:        string(loader.KindNeoForge),
		LoaderVersion:     loaderVersion,
		MCVersion:         mcVersion,
		RecipeFingerprint: s.recipeFingerprint(loader.KindNeoForge, mcVersion, loaderVersion),
		VersionJSON:       []string{loaderJSONRel, parentJSONRel},
	})
	if err != nil {
		t.Fatalf("构建旧格式清单失败：%v", err)
	}
	patchedEntry, err := core.NewManifestFile(s.root, patchedRel, core.GroupProcessor)
	if err != nil {
		t.Fatal(err)
	}
	legacyManifest.Files = append(legacyManifest.Files, patchedEntry)
	if err := core.WriteManifest(s.root, legacyManifest); err != nil {
		t.Fatalf("写入旧格式清单失败：%v", err)
	}
	manifest, found, err := core.ReadManifest(s.root, versionID)
	if err != nil || !found {
		t.Fatalf("读取清单：found=%t err=%v", found, err)
	}
	if manifestCoversRuntimeLibraries(s.root, manifest) {
		t.Fatal("旧清单不能因共享缓存有 universal 就判为完整")
	}
	if _, reusable := s.installedVersionID(loader.KindNeoForge, mcVersion, loaderVersion); reusable {
		t.Fatal("旧 NeoForge 安装不能通过已安装复用检查")
	}
	if err := s.materializeInstanceCore(item.ID, versionID, true); err != nil {
		t.Fatalf("构造旧实例核心失败：%v", err)
	}
	if instanceCoreVersionInstalled(s.root, item.ID, versionID) {
		t.Fatal("旧 NeoForge 实例核心不能绕过启动完整性检查")
	}
	s.mu.Lock()
	item, err = s.getLocked(item.ID)
	if err == nil {
		item.Loader = string(loader.KindNeoForge)
		item.LoaderVersion = loaderVersion
		item.VersionID = versionID
		item.InstallationState = "installed"
		err = s.saveLocked(item)
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	called := false
	repair, err := s.repairWithRunner(context.Background(), item.ID, nil, func(context.Context, string, download.TransferPlan, float64, float64) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if repair.NeedsReinstall || called || repair.Repaired == 0 {
		updatedManifest, _, _ := core.ReadManifest(instanceCoreRootPackage(s.root, item.ID), versionID)
		t.Fatalf("旧 NeoForge 清单应从下载缓存补记 universal 完成迁移，无需重装：report=%+v repairCalled=%t oldFiles=%+v newFiles=%+v covers=%t", repair, called, manifest.Files, updatedManifest.Files, manifestCoversRuntimeLibraries(instanceCoreRootPackage(s.root, item.ID), updatedManifest))
	}
	if !instanceCoreVersionInstalled(s.root, item.ID, versionID) {
		t.Fatal("迁移后旧 NeoForge 实例应通过启动完整性检查")
	}
	instanceCore, coreErr := s.instanceCoreRootFor(item.ID)
	if coreErr != nil {
		t.Fatal(coreErr)
	}
	universalAbs := filepath.Join(instanceCore, filepath.FromSlash("libraries/net/neoforged/neoforge/26.4.1.7-beta/neoforge-26.4.1.7-beta-universal.jar"))
	if info, statErr := os.Stat(universalAbs); statErr != nil || info.Size() == 0 {
		t.Fatalf("迁移后实例 core 应包含 universal：%v", statErr)
	}
	if manifestText := patchedJarManifest(t, filepath.Join(instanceCore, filepath.FromSlash(patchedRel))); !strings.Contains(manifestText, "Minecraft-Dists: client") {
		t.Fatalf("迁移后补丁客户端应带发行版属性: %q", manifestText)
	}
	migratedManifest, found, readErr := core.ReadManifest(instanceCore, versionID)
	if readErr != nil || !found {
		t.Fatalf("读取迁移后清单失败: %v", readErr)
	}
	if report, verifyErr := core.VerifyManifest(instanceCore, migratedManifest, core.VerifyFull); verifyErr != nil || !report.Complete() {
		t.Fatalf("迁移后补丁 jar 的清单哈希必须同步更新: report=%+v err=%v", report, verifyErr)
	}
}

// TestWriteCoreManifestFailsWithoutVersionJSON 验证缺版本 JSON 时拒绝写清单。
//
// 写不出清单就等于「安装未完成」，下次启动会重装；若放行一份不完整清单，
// 下次启动会跳过安装并在合并阶段才失败。
func TestWriteCoreManifestFailsWithoutVersionJSON(t *testing.T) {
	s := testService(t)
	err := s.writeCoreManifest(loader.KindVanilla, "26.3", "", "26.3", installArtifacts{})
	if err == nil {
		t.Fatal("缺版本 JSON 时应拒绝写清单")
	}
}

// TestWriteCoreManifestIncludesInheritChain 验证清单记录整条继承链。
//
// 只记录子版本时，父版本 JSON 被删除后快速校验发现不了，
// 启动会在合并阶段才失败。
func TestWriteCoreManifestIncludesInheritChain(t *testing.T) {
	s := testService(t)
	writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)
	writeVersionJSONAt(t, s.root, "26.3-forge-66.1.0", `{"id":"26.3-forge-66.1.0","inheritsFrom":"26.3"}`)

	if err := s.writeCoreManifest(loader.KindForge, "26.3", "66.1.0", "26.3-forge-66.1.0", installArtifacts{}); err != nil {
		t.Fatalf("写入清单失败: %v", err)
	}
	manifest, found, err := core.ReadManifest(s.root, "26.3-forge-66.1.0")
	if err != nil || !found {
		t.Fatalf("读取清单失败: %v %v", found, err)
	}
	versionJSONs := manifest.FilesOfGroup(core.GroupVersionJSON)
	if len(versionJSONs) != 2 {
		t.Fatalf("继承链期望 2 个版本 JSON，实际 %d（%+v）", len(versionJSONs), versionJSONs)
	}
}

// ===== 已安装判定 =====

// TestInstalledVersionIDReusesCompleteInstall 验证完整安装被识别。
func TestInstalledVersionIDReusesCompleteInstall(t *testing.T) {
	s := testService(t)
	writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)
	if err := s.writeCoreManifest(loader.KindVanilla, "26.3", "", "26.3", installArtifacts{}); err != nil {
		t.Fatal(err)
	}

	versionID, installed := s.installedVersionID(loader.KindVanilla, "26.3", "")
	if !installed || versionID != "26.3" {
		t.Fatalf("应识别为已安装，实际 %q %v", versionID, installed)
	}
}

// TestInstalledVersionIDRejectsMissingFile 验证文件缺失时不再视为已安装。
//
// 这是「清单存在但内容被破坏」的核心用例：只判断清单文件存在会让用户
// 看到「已安装」却启动失败。
func TestInstalledVersionIDRejectsMissingFile(t *testing.T) {
	s := testService(t)
	writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)
	libRel := writeLibrary(t, s.root, "com/example/lib/1.0/lib-1.0.jar", "library bytes")
	if err := s.writeCoreManifest(loader.KindVanilla, "26.3", "", "26.3", installArtifacts{Downloaded: []string{libRel}}); err != nil {
		t.Fatal(err)
	}

	// 删除清单记录的一个文件，模拟「装完后又丢文件」。
	if err := os.Remove(filepath.Join(s.root, filepath.FromSlash(libRel))); err != nil {
		t.Fatal(err)
	}

	if _, installed := s.installedVersionID(loader.KindVanilla, "26.3", ""); installed {
		t.Fatal("文件缺失时不应视为已安装")
	}
}

// TestInstalledVersionIDRejectsMissingManifest 验证没有清单时视为未安装。
func TestInstalledVersionIDRejectsMissingManifest(t *testing.T) {
	s := testService(t)
	writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)

	if _, installed := s.installedVersionID(loader.KindVanilla, "26.3", ""); installed {
		t.Fatal("没有清单时不应视为已安装")
	}
}

// TestInstalledVersionIDRejectsRecipeChange 验证配方变化后不再复用。
//
// 安装器或平台发生变化时，旧产物不能当作当前配方的结果。
func TestInstalledVersionIDRejectsRecipeChange(t *testing.T) {
	s := testService(t)
	writeVersionJSONAt(t, s.root, "26.3", `{"id":"26.3"}`)
	if err := s.writeCoreManifest(loader.KindVanilla, "26.3", "", "26.3", installArtifacts{}); err != nil {
		t.Fatal(err)
	}

	// 篡改清单的配方指纹，模拟「用另一套配方装过」。
	manifest, found, err := core.ReadManifest(s.root, "26.3")
	if err != nil || !found {
		t.Fatal(err)
	}
	manifest.RecipeFingerprint = "stale-recipe"
	if err := core.WriteManifest(s.root, manifest); err != nil {
		t.Fatal(err)
	}

	if _, installed := s.installedVersionID(loader.KindVanilla, "26.3", ""); installed {
		t.Fatal("配方指纹不一致时不应复用")
	}
}

// writeLibrary 在核心 libraries 下写入一个文件并返回相对路径。
func writeLibrary(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := "libraries/" + rel
	fixtureWrite(t, filepath.Join(root, filepath.FromSlash(full)), []byte(content))
	return full
}
