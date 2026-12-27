package instance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/version"
)

type legacyAssetFixture struct {
	service      *InstanceService
	item         Instance
	indexID      string
	logicalPaths []string
}

// installLegacyAssetFixture 用真实的对象展开、虚拟目录组装、清单写入与
// 实例核心物化流程安装一个旧式资源布局的小型夹具，只在下载执行处注入内存数据。
func installLegacyAssetFixture(t *testing.T, mcVersion, indexID string, virtual, mapToResources bool) legacyAssetFixture {
	t.Helper()
	s := testService(t)
	cfg := testConfig("旧式资源夹具")
	cfg.MCVersion = mcVersion
	item, err := s.CreateInstance(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeVersionJSONAt(t, s.root, mcVersion, fmt.Sprintf(`{"id":%q,"type":"release","mainClass":"net.minecraft.client.main.Main","assets":%q,"libraries":[]}`, mcVersion, indexID))
	clientBody := []byte("client jar " + mcVersion)
	clientRel := "versions/" + mcVersion + "/" + mcVersion + ".jar"
	fixtureWrite(t, filepath.Join(s.root, filepath.FromSlash(clientRel)), clientBody)

	assets := map[string][]byte{
		"lang/en_US.lang":      []byte("lang " + mcVersion),
		"sound/test.ogg":       []byte("sound " + mcVersion),
		"icons/icon_16x16.png": []byte("icon " + mcVersion),
	}
	byHash := make(map[string][]byte, len(assets))
	entries := make([]string, 0, len(assets)+1)
	logicalPaths := make([]string, 0, len(assets)+1)
	for logical, body := range assets {
		hash := fixtureHash(body)
		byHash[hash] = body
		entries = append(entries, fmt.Sprintf(`%q:{"hash":%q,"size":%d}`, logical, hash, len(body)))
		logicalPaths = append(logicalPaths, logical)
	}
	// 两个逻辑名共享同一对象，验证虚拟目录按逻辑名展开而对象只存一份。
	aliasBody := assets["lang/en_US.lang"]
	aliasHash := fixtureHash(aliasBody)
	entries = append(entries, fmt.Sprintf(`"lang/en_US (copy).lang":{"hash":%q,"size":%d}`, aliasHash, len(aliasBody)))
	logicalPaths = append(logicalPaths, "lang/en_US (copy).lang")
	indexJSON := fmt.Sprintf(`{"objects":{%s},"virtual":%t,"map_to_resources":%t}`, strings.Join(entries, ","), virtual, mapToResources)
	fixtureWrite(t, filepath.Join(s.root, "assets", "indexes", indexID+".json"), []byte(indexJSON))

	prepared := version.Installation{
		Plan: download.TransferPlan{
			VersionID: mcVersion,
			PlanHash:  "legacy-assets-" + mcVersion,
			Items: []download.PlanItem{{
				TargetRelPath: clientRel,
			}},
		},
		AssetIndexID: indexID,
		JavaMajor:    8,
	}
	run := func(_ context.Context, _ string, plan download.TransferPlan, _, _ float64) error {
		for _, entry := range plan.Items {
			if !strings.HasPrefix(entry.TargetRelPath, assetsPrefix) {
				continue
			}
			hash := filepath.Base(filepath.FromSlash(entry.TargetRelPath))
			body, ok := byHash[hash]
			if !ok {
				return fmt.Errorf("夹具没有对象 %s", hash)
			}
			fixtureWrite(t, filepath.Join(s.root, filepath.FromSlash(entry.TargetRelPath)), body)
		}
		return nil
	}
	s.installer = func(ctx context.Context, installed Instance) error {
		artifacts, installErr := s.installPrepared(ctx, installed, prepared, run)
		if installErr != nil {
			return installErr
		}
		if err := s.writeCoreManifest(loader.KindVanilla, mcVersion, "", mcVersion, artifacts); err != nil {
			return err
		}
		return s.setResolvedVersionID(installed.ID, mcVersion)
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	s.workers.Wait()
	s.mu.Lock()
	stored, err := s.getLocked(item.ID)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if stored.InstallationState != "installed" {
		t.Fatalf("旧式资源安装未完成: %+v", stored)
	}
	return legacyAssetFixture{service: s, item: stored, indexID: indexID, logicalPaths: logicalPaths}
}

func (f legacyAssetFixture) coreRoot(t *testing.T) string {
	t.Helper()
	root, err := f.service.instanceCoreRootFor(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func (f legacyAssetFixture) resourcesDir(t *testing.T) string {
	t.Helper()
	root, err := managedPath(f.service.root, activeGameRel(f.item.ID))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "resources")
}

func TestLegacyVirtualAssetsInstallMaterializesCore(t *testing.T) {
	fixture := installLegacyAssetFixture(t, "1.6.4", "legacy", true, false)
	coreRoot := fixture.coreRoot(t)
	for _, logical := range fixture.logicalPaths {
		rel := "assets/virtual/legacy/" + logical
		for name, root := range map[string]string{"共享核心": fixture.service.root, "实例核心": coreRoot} {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
				t.Fatalf("%s 缺少旧式虚拟资源 %s: %v", name, logical, err)
			}
		}
	}
	manifest, found, err := core.ReadManifest(coreRoot, "1.6.4")
	if err != nil || !found {
		t.Fatalf("读取实例清单失败: found=%v err=%v", found, err)
	}
	required := 0
	for _, file := range manifest.Files {
		if strings.HasPrefix(file.Path, "assets/virtual/legacy/") {
			required++
		}
	}
	if required != len(fixture.logicalPaths) {
		t.Fatalf("清单旧式虚拟文件数 = %d，期望 %d", required, len(fixture.logicalPaths))
	}
	report, verifyErr := core.VerifyManifest(coreRoot, manifest, core.VerifyFull)
	if verifyErr != nil || !report.Complete() {
		t.Fatalf("旧式虚拟布局安装后核心应完整: err=%v problems=%v", verifyErr, report.ProblemFiles())
	}
	if _, statErr := os.Stat(fixture.resourcesDir(t)); !os.IsNotExist(statErr) {
		t.Fatalf("1.6.4 virtual 布局不应创建 map_to_resources 的游戏目录 resources: %v", statErr)
	}
}

func TestLegacyMapToResourcesInstallCopiesToGameDirectory(t *testing.T) {
	fixture := installLegacyAssetFixture(t, "1.5.2", "pre-1.6", false, true)
	coreRoot := fixture.coreRoot(t)
	for _, logical := range fixture.logicalPaths {
		for name, root := range map[string]string{"实例核心虚拟目录": coreRoot, "实例游戏目录 resources": fixture.resourcesDir(t)} {
			rel := "assets/virtual/pre-1.6/" + logical
			if name == "实例游戏目录 resources" {
				rel = logical
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
				t.Fatalf("%s 缺少 %s: %v", name, logical, err)
			}
		}
	}
	manifest, found, err := core.ReadManifest(coreRoot, "1.5.2")
	if err != nil || !found {
		t.Fatalf("读取实例清单失败: found=%v err=%v", found, err)
	}
	report, verifyErr := core.VerifyManifest(coreRoot, manifest, core.VerifyFull)
	if verifyErr != nil || !report.Complete() {
		t.Fatalf("旧式 map_to_resources 安装后核心应完整: err=%v problems=%v", verifyErr, report.ProblemFiles())
	}
}

func TestLegacyVirtualAssetRepairRestoresDerivedFile(t *testing.T) {
	fixture := installLegacyAssetFixture(t, "1.6.4", "legacy", true, false)
	redirectLaunchDataRoot(t, fixture.service)
	stubPrepareForRepair(t, download.TransferPlan{VersionID: "1.6.4"})
	virtualRel := "assets/virtual/legacy/lang/en_US.lang"
	if err := os.Remove(filepath.Join(fixture.coreRoot(t), filepath.FromSlash(virtualRel))); err != nil {
		t.Fatal(err)
	}
	report, err := fixture.service.repairWithRunner(context.Background(), fixture.item.ID, nil,
		func(context.Context, string, download.TransferPlan, float64, float64) error {
			t.Fatal("对象与共享虚拟目录均完整时不应重新下载")
			return nil
		})
	if err != nil {
		t.Fatalf("修复旧式虚拟资源失败: %v", err)
	}
	if report.NeedsReinstall || report.Repaired < 1 {
		t.Fatalf("应原位修复旧式虚拟资源，实际 %+v", report)
	}
	if _, err := os.Stat(filepath.Join(fixture.coreRoot(t), filepath.FromSlash(virtualRel))); err != nil {
		t.Fatalf("虚拟资源未被恢复: %v", err)
	}
}

func TestLegacyMapToResourcesRepairAndRebuildRestoreGameResources(t *testing.T) {
	fixture := installLegacyAssetFixture(t, "1.4.7", "pre-1.6", false, true)
	redirectLaunchDataRoot(t, fixture.service)
	stubPrepareForRepair(t, download.TransferPlan{VersionID: "1.4.7"})
	restoreRel := "sound/test.ogg"
	resourcesFile := filepath.Join(fixture.resourcesDir(t), filepath.FromSlash(restoreRel))
	if err := os.Remove(resourcesFile); err != nil {
		t.Fatal(err)
	}
	report, err := fixture.service.repairWithRunner(context.Background(), fixture.item.ID, nil,
		func(context.Context, string, download.TransferPlan, float64, float64) error {
			t.Fatal("仅实例 resources 缺失时不应重新下载")
			return nil
		})
	if err != nil {
		t.Fatalf("修复旧式 resources 失败: %v", err)
	}
	if report.NeedsReinstall || report.Repaired < 1 {
		t.Fatalf("应恢复旧式 resources，实际 %+v", report)
	}
	if _, err := os.Stat(resourcesFile); err != nil {
		t.Fatalf("修复未恢复实例 resources: %v", err)
	}

	if err := os.Remove(resourcesFile); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.rebuildInstanceCore(context.Background(), fixture.item.ID, func(string, float64) {}); err != nil {
		t.Fatalf("重建旧式资源实例核心失败: %v", err)
	}
	if _, err := os.Stat(resourcesFile); err != nil {
		t.Fatalf("重建后未重新同步实例 resources: %v", err)
	}
	manifest, found, err := core.ReadManifest(fixture.coreRoot(t), "1.4.7")
	if err != nil || !found {
		t.Fatalf("重建后无法读取清单: found=%v err=%v", found, err)
	}
	if verify, verifyErr := core.VerifyManifest(fixture.coreRoot(t), manifest, core.VerifyFull); verifyErr != nil || !verify.Complete() {
		t.Fatalf("重建后核心应完整: err=%v problems=%v", verifyErr, verify.ProblemFiles())
	}
}
