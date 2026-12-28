package instance

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
)

func fakeLegacyFMLSpec(t *testing.T, body string) loader.LegacyFMLFile {
	t.Helper()
	digest := sha1.Sum([]byte(body))
	spec := loader.LegacyFMLFile{
		Name:          "legacy-test.jar",
		SHA1:          hex.EncodeToString(digest[:]),
		Size:          int64(len(body)),
		TargetRelPath: "libraries/legacy-fml/1.5.2/legacy-test.jar",
	}
	original := legacyFMLGameLibraries
	legacyFMLGameLibraries = func(minecraftVersion string) []loader.LegacyFMLFile {
		if minecraftVersion == "1.5.2" {
			return []loader.LegacyFMLFile{spec}
		}
		return nil
	}
	t.Cleanup(func() { legacyFMLGameLibraries = original })
	return spec
}

func manifestContainsPath(manifest core.Manifest, path string) bool {
	for _, file := range manifest.Files {
		if file.Path == path {
			return true
		}
	}
	return false
}

// newLegacyFMLTestInstance 创建一个带完整旧 FML 核心清单的已安装测试实例。
// 状态写回走正式索引保存路径，确保实例目录的 instance.json 与数据库一致。
func newLegacyFMLTestInstance(t *testing.T, s *InstanceService, name string, spec loader.LegacyFMLFile, body string) (Instance, string) {
	t.Helper()
	config := testConfig(name)
	config.MCVersion = "1.5.2"
	config.Loader = string(loader.KindForge)
	config.LoaderVersion = "7.8.1.738"
	item, err := s.CreateInstance(config)
	if err != nil {
		t.Fatalf("创建 Forge 1.5.2 测试实例失败：%v", err)
	}
	versionID, versionErr := loader.VersionID(loader.KindForge, config.MCVersion, config.LoaderVersion)
	if versionErr != nil {
		t.Fatal(versionErr)
	}
	coreRoot := instanceCoreRootPackage(s.root, item.ID)
	versionRel := "loaders/" + versionID + "/" + versionID + ".json"
	fixtureWrite(t, filepath.Join(coreRoot, filepath.FromSlash(versionRel)), []byte(`{"id":"`+versionID+`"}`))
	fixtureWrite(t, filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath)), []byte(body))
	versionFile, err := core.NewManifestFile(coreRoot, versionRel, core.GroupVersionJSON)
	if err != nil {
		t.Fatal(err)
	}
	legacyFile, err := core.NewManifestFile(coreRoot, spec.TargetRelPath, core.GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.WriteManifest(coreRoot, core.Manifest{
		SchemaVersion: 2,
		Identity:      "forge:1.5.2:7.8.1.738",
		VersionID:     versionID,
		VersionDir:    "loaders/" + versionID,
		LoaderKind:    string(loader.KindForge),
		LoaderVersion: config.LoaderVersion,
		MCVersion:     config.MCVersion,
		InstalledAtMs: 1,
		Files:         []core.ManifestFile{versionFile, legacyFile},
	}); err != nil {
		t.Fatal(err)
	}

	s.mu.Lock()
	stored, getErr := s.getLocked(item.ID)
	if getErr != nil {
		s.mu.Unlock()
		t.Fatal(getErr)
	}
	stored.VersionID = versionID
	stored.InstallationState = "installed"
	stored.InstallationProgress = 1
	if saveErr := s.saveLocked(stored); saveErr != nil {
		s.mu.Unlock()
		t.Fatal(saveErr)
	}
	s.mu.Unlock()
	return stored, coreRoot
}

func TestLegacyFMLCopiesOnlyManifestedCoreFileAndCleansOwnedCopy(t *testing.T) {
	root := t.TempDir()
	instanceID := "legacy-fml-test"
	versionID := "1.5.2-forge-7.8.1.738"
	body := "legacy-fml-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	coreRoot := instanceCoreRootPackage(root, instanceID)
	corePath := filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))
	fixtureWrite(t, corePath, []byte(body))
	file, err := core.NewManifestFile(coreRoot, spec.TargetRelPath, core.GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.WriteManifest(coreRoot, core.Manifest{
		SchemaVersion: 2,
		Identity:      "forge:1.5.2:7.8.1.738",
		VersionID:     versionID,
		VersionDir:    "loaders/" + versionID,
		LoaderKind:    string(loader.KindForge),
		LoaderVersion: "7.8.1.738",
		MCVersion:     "1.5.2",
		InstalledAtMs: 1,
		Files:         []core.ManifestFile{file},
	}); err != nil {
		t.Fatal(err)
	}

	copied, err := ensureLegacyFMLInGameDir(root, instanceID, versionID)
	if err != nil || copied != 1 {
		t.Fatalf("首次同步应复制 1 个文件：copied=%d err=%v", copied, err)
	}
	gamePath, err := legacyFMLGamePath(root, instanceID, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(gamePath); err != nil || string(data) != body {
		t.Fatalf("游戏目录中的旧 FML 库不正确：%q err=%v", data, err)
	}
	if copied, err := ensureLegacyFMLInGameDir(root, instanceID, versionID); err != nil || copied != 0 {
		t.Fatalf("有效副本不应重复复制：copied=%d err=%v", copied, err)
	}

	// 用户自行替换或放置的同名文件不能被当作启动器产物删除。
	fixtureWrite(t, gamePath, []byte("user-owned"))
	removeLegacyFMLFromGameDir(root, instanceID)
	if data, err := os.ReadFile(gamePath); err != nil || string(data) != "user-owned" {
		t.Fatalf("清理误删了内容不同的用户文件：%q err=%v", data, err)
	}

	fixtureWrite(t, gamePath, []byte(body))
	removeLegacyFMLFromGameDir(root, instanceID)
	if _, err := os.Stat(gamePath); !os.IsNotExist(err) {
		t.Fatalf("内容与固定表一致的文件应由清理流程移除：%v", err)
	}
}

func TestLegacyFMLRejectsCorruptCoreInsteadOfCopying(t *testing.T) {
	root := t.TempDir()
	instanceID := "legacy-fml-corrupt"
	versionID := "1.5.2-forge-7.8.1.738"
	body := "legacy-fml-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	coreRoot := instanceCoreRootPackage(root, instanceID)
	corePath := filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))
	fixtureWrite(t, corePath, []byte("corrupted"))
	file, err := core.NewManifestFile(coreRoot, spec.TargetRelPath, core.GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.WriteManifest(coreRoot, core.Manifest{
		SchemaVersion: 2,
		Identity:      "forge:1.5.2:7.8.1.738",
		VersionID:     versionID,
		VersionDir:    "loaders/" + versionID,
		LoaderKind:    string(loader.KindForge),
		LoaderVersion: "7.8.1.738",
		MCVersion:     "1.5.2",
		InstalledAtMs: 1,
		Files:         []core.ManifestFile{file},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := ensureLegacyFMLInGameDir(root, instanceID, versionID); err == nil {
		t.Fatal("损坏的核心副本应阻止启动前同步并提示修复")
	}
	gamePath, pathErr := legacyFMLGamePath(root, instanceID, spec.Name)
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	if _, err := os.Stat(gamePath); !os.IsNotExist(err) {
		t.Fatalf("损坏的库不应复制到游戏目录：%v", err)
	}
}

func TestLegacyFMLRepairRestoresCoreAndGameDir(t *testing.T) {
	root := t.TempDir()
	instanceID := "legacy-fml-repair"
	versionID := "1.5.2-forge-7.8.1.738"
	body := "legacy-fml-repair-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	coreRoot := instanceCoreRootPackage(root, instanceID)
	corePath := filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))
	fixtureWrite(t, corePath, []byte(body))
	file, err := core.NewManifestFile(coreRoot, spec.TargetRelPath, core.GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	manifest := core.Manifest{
		SchemaVersion: 2,
		Identity:      "forge:1.5.2:7.8.1.738",
		VersionID:     versionID,
		VersionDir:    "loaders/" + versionID,
		LoaderKind:    string(loader.KindForge),
		LoaderVersion: "7.8.1.738",
		MCVersion:     "1.5.2",
		InstalledAtMs: 1,
		Files:         []core.ManifestFile{file},
	}
	if err := core.WriteManifest(coreRoot, manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(corePath); err != nil {
		t.Fatal(err)
	}

	s := &InstanceService{root: root}
	planned := false
	runPlan := func(_ context.Context, _ string, plan download.TransferPlan, _, _ float64) error {
		planned = true
		if len(plan.Items) != 1 || plan.Items[0].TargetRelPath != spec.TargetRelPath ||
			plan.Items[0].ExpectedSHA1 != spec.SHA1 || plan.Items[0].ExpectedSize != spec.Size {
			t.Fatalf("修复下载计划未使用固定旧 FML 文件表：%+v", plan.Items)
		}
		// 下载器把共享缓存写入数据根；修复流程随后复制到实例 core。
		fixtureWrite(t, filepath.Join(root, filepath.FromSlash(spec.TargetRelPath)), []byte(body))
		return nil
	}

	repaired, err := s.repairLegacyFMLSupport(context.Background(), instanceID, manifest, coreRoot, versionID, runPlan)
	if err != nil {
		t.Fatalf("修复旧 FML 兼容库失败：%v", err)
	}
	if !planned || repaired != 2 {
		t.Fatalf("修复应下载并恢复核心与游戏目录两份文件：planned=%v repaired=%d", planned, repaired)
	}
	if data, err := os.ReadFile(corePath); err != nil || string(data) != body {
		t.Fatalf("实例核心未恢复旧 FML 库：%q err=%v", data, err)
	}
	gamePath, pathErr := legacyFMLGamePath(root, instanceID, spec.Name)
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	if data, err := os.ReadFile(gamePath); err != nil || string(data) != body {
		t.Fatalf("游戏目录未恢复旧 FML 库：%q err=%v", data, err)
	}
}

func TestLegacyFMLRebuildKeepsManagedCoreAndUserGameFiles(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	body := "legacy-fml-rebuild-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	item, coreRoot := newLegacyFMLTestInstance(t, s, "重建边界", spec, body)
	if _, err := ensureLegacyFMLInGameDir(s.root, item.ID, item.VersionID); err != nil {
		t.Fatalf("准备游戏目录旧 FML 文件失败：%v", err)
	}
	gamePath, err := legacyFMLGamePath(s.root, item.ID, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(filepath.Dir(gamePath), "user-own.jar")
	fixtureWrite(t, userFile, []byte("user content"))

	if _, err := s.RebuildInstanceCore(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatalf("重建 Forge 1.5.2 实例失败：%v", err)
	}
	manifest, found, err := core.ReadManifest(coreRoot, item.VersionID)
	if err != nil || !found {
		t.Fatalf("重建后清单不可读：found=%v err=%v", found, err)
	}
	if !manifestContainsPath(manifest, spec.TargetRelPath) {
		t.Fatalf("重建后清单丢失旧 FML 文件：%+v", manifest.Files)
	}
	if data, err := os.ReadFile(filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))); err != nil || string(data) != body {
		t.Fatalf("重建后实例核心缺少旧 FML 文件：%q err=%v", data, err)
	}
	if data, err := os.ReadFile(gamePath); err != nil || string(data) != body {
		t.Fatalf("重建不应破坏游戏目录中的旧 FML 文件：%q err=%v", data, err)
	}
	if data, err := os.ReadFile(userFile); err != nil || string(data) != "user content" {
		t.Fatalf("重建核心不得清理游戏目录中的用户文件：%q err=%v", data, err)
	}
}

func TestLegacyFMLDeleteOnlyRemovesOwnedInstanceFiles(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	body := "legacy-fml-delete-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	removed, _ := newLegacyFMLTestInstance(t, s, "删除边界 A", spec, body)
	kept, _ := newLegacyFMLTestInstance(t, s, "删除边界 B", spec, body)
	for _, item := range []Instance{removed, kept} {
		if _, err := ensureLegacyFMLInGameDir(s.root, item.ID, item.VersionID); err != nil {
			t.Fatalf("准备实例 %s 的旧 FML 文件失败：%v", item.Name, err)
		}
	}
	removedGamePath, err := legacyFMLGamePath(s.root, removed.ID, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	keptGamePath, err := legacyFMLGamePath(s.root, kept.ID, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	// 数据根库文件是共享下载缓存；删除实例只能清实例自己，不应回收它。
	sharedCachePath := filepath.Join(s.root, filepath.FromSlash(spec.TargetRelPath))
	fixtureWrite(t, sharedCachePath, []byte(body))

	if _, err := s.DeleteInstance(IDRequest{InstanceID: removed.ID}); err != nil {
		t.Fatalf("删除 Forge 1.5.2 实例失败：%v", err)
	}
	trash, err := s.ListInstanceTrash()
	if err != nil || len(trash.Items) != 1 {
		t.Fatalf("删除后应归档到回收站：items=%d err=%v", len(trash.Items), err)
	}
	if _, err := s.DeleteInstancePermanently(TrashIDRequest{TrashID: trash.Items[0].TrashID}); err != nil {
		t.Fatalf("永久删除失败：%v", err)
	}
	if _, err := os.Stat(removedGamePath); !os.IsNotExist(err) {
		t.Fatalf("永久删除后原实例的旧 FML 文件仍存在：%v", err)
	}
	if data, err := os.ReadFile(keptGamePath); err != nil || string(data) != body {
		t.Fatalf("删除一个实例不应影响另一实例的旧 FML 文件：%q err=%v", data, err)
	}
	if data, err := os.ReadFile(sharedCachePath); err != nil || string(data) != body {
		t.Fatalf("删除实例不应清理共享旧 FML 缓存：%q err=%v", data, err)
	}
	list, err := s.ListInstances()
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != kept.ID {
		t.Fatalf("删除后应仅保留另一实例：%+v err=%v", list.Items, err)
	}
}

func TestLegacyFMLFormalLaunchRestoresCorruptGameLibrary(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	previousService := defaultInstanceService
	defaultInstanceService = s
	t.Cleanup(func() { defaultInstanceService = previousService })
	body := "legacy-fml-launch-fixture"
	spec := fakeLegacyFMLSpec(t, body)
	item, _ := newLegacyFMLTestInstance(t, s, "启动边界", spec, body)
	gamePath, err := legacyFMLGamePath(s.root, item.ID, spec.Name)
	if err != nil {
		t.Fatal(err)
	}
	// 游戏目录中的旧 FML 库缺失或被替换时，正式启动前应从已核验的实例核心补回。
	fixtureWrite(t, gamePath, []byte("tampered"))
	config, err := ResolveLaunchConfigForStart(item.ID)
	if err != nil {
		t.Fatalf("Forge 1.5.2 正式启动前校验失败：%v", err)
	}
	if !config.Installed {
		t.Fatal("完整核心的 Forge 1.5.2 实例应通过正式启动校验")
	}
	if data, err := os.ReadFile(gamePath); err != nil || string(data) != body {
		t.Fatalf("正式启动前未恢复游戏目录旧 FML 库：%q err=%v", data, err)
	}

	// 删除实例后不能再从其核心补文件，避免把已删除实例的资产带入运行。
	if _, err := s.DeleteInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveLaunchConfigForStart(item.ID); err == nil {
		t.Fatal("已删除实例不应再通过启动校验")
	}
}
