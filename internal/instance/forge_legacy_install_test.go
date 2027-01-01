package instance

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/source"
	"example.com/ninevoxel/launcher/internal/version"
)

func legacyInstanceSHA1(body []byte) string {
	sum := sha1.Sum(body)
	return hex.EncodeToString(sum[:])
}

// writeLegacyForgeInstaller 构造一个自包含的旧版 Forge 安装器夹具。
// 所有库都带官方校验和/大小声明，测试过程不访问网络；真实 1.7.10 安装器里
// 缺失 checksums 的库由 loader 包测试用 mock HTTP 覆盖。
func writeLegacyForgeInstaller(t *testing.T, universalBytes []byte) (installerPath, canonicalLoader, canonicalID, universalRel, launchRel string) {
	t.Helper()
	const mc = "1.7.10"
	const loaderVersion = "10.13.4.1614-1.7.10"
	const launchSHA1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	canonicalLoader = loaderVersion
	canonicalID = mc + "-forge-" + loaderVersion
	coordinate := mc + "-" + loaderVersion
	installPath := "net.minecraftforge:forge:" + coordinate
	universalFileName := "forge-" + coordinate + "-universal.jar"
	universalRel = "libraries/net/minecraftforge/forge/" + coordinate + "/forge-" + coordinate + ".jar"
	launchRel = "libraries/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar"
	launchURL := "https://libraries.minecraft.net/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar"

	profile := map[string]any{
		"install": map[string]any{
			"profileName": "Forge",
			"target":      "1.7.10-Forge10.13.4.1614-1.7.10",
			"path":        installPath,
			"version":     "Forge " + loaderVersion,
			"filePath":    universalFileName,
			"minecraft":   mc,
		},
		"versionInfo": map[string]any{
			"id":                 "1.7.10-Forge10.13.4.1614-1.7.10",
			"inheritsFrom":       mc,
			"mainClass":          "net.minecraft.launchwrapper.Launch",
			"minecraftArguments": "--username ${auth_player_name} --tweakClass cpw.mods.fml.common.launcher.FMLTweaker",
			"libraries": []map[string]any{
				{
					"name":      installPath,
					"url":       "https://maven.minecraftforge.net/",
					"checksums": []string{legacyInstanceSHA1(universalBytes)},
				},
				{
					"name":      "net.minecraft:launchwrapper:1.12",
					"url":       "https://libraries.minecraft.net/",
					"checksums": []string{launchSHA1},
					"downloads": map[string]any{"artifact": map[string]any{
						"url":  launchURL,
						"sha1": launchSHA1,
						"size": 1024,
					}},
				},
			},
		},
	}

	installerPath = filepath.Join(t.TempDir(), "forge-1.7.10-legacy-installer.jar")
	file, err := os.Create(installerPath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	write := func(name string, body []byte) {
		entry, createErr := archive.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write(body); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	encodedProfile, _ := json.Marshal(profile)
	write("install_profile.json", encodedProfile)
	write(universalFileName, universalBytes)
	if closeErr := archive.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if closeErr := file.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return installerPath, canonicalLoader, canonicalID, universalRel, launchRel
}

func TestInstallLegacyForgeWithoutJavaOrProcessorsRecordsManifestAndMaterializesCore(t *testing.T) {
	s := testService(t)
	config := testConfig("legacy forge 1.7.10")
	config.MCVersion = "1.7.10"
	config.Loader = "forge"
	// 历史实例/调用只保存了 promotions 的短别名。
	config.LoaderVersion = "10.13.4.1614"
	item, err := s.CreateInstance(config)
	if err != nil {
		t.Fatal(err)
	}
	universalBytes := []byte("legacy-universal-jar-payload")
	installerPath, canonicalLoader, canonicalID, universalRel, launchRel := writeLegacyForgeInstaller(t, universalBytes)

	vanillaDir := filepath.Join(s.root, "versions", "1.7.10")
	fixtureWrite(t, filepath.Join(vanillaDir, "1.7.10.jar"), []byte("vanilla-client-jar"))
	fixtureWrite(t, filepath.Join(vanillaDir, "1.7.10.json"), []byte(`{"id":"1.7.10","libraries":[]}`))

	originalPrepareInstaller := prepareLoaderInstaller
	originalPrepareBase := prepareInstallerBaseVersionHook
	originalRunBase := runInstallerBaseInstall
	originalRunProcessors := runForgeProcessors
	originalRunPlan := runLoaderInstallPlan
	originalPlanForgeInstall := planForgeInstall
	t.Cleanup(func() {
		prepareLoaderInstaller = originalPrepareInstaller
		prepareInstallerBaseVersionHook = originalPrepareBase
		runInstallerBaseInstall = originalRunBase
		runForgeProcessors = originalRunProcessors
		runLoaderInstallPlan = originalRunPlan
		planForgeInstall = originalPlanForgeInstall
	})

	var requestedLoaderVersion string
	prepareLoaderInstaller = func(_ context.Context, kind loader.Kind, mc, loaderVersion string, _ *source.Selector) (loader.Installer, *loader.Error) {
		if kind != loader.KindForge || mc != "1.7.10" {
			t.Fatalf("unexpected installer request: %s %s %s", kind, mc, loaderVersion)
		}
		requestedLoaderVersion = loaderVersion
		return loader.Installer{
			Plan:          download.TransferPlan{VersionID: canonicalID, PlanHash: "legacy-installer-fixture"},
			InstallerPath: installerPath,
			VersionID:     canonicalID,
			LoaderVersion: canonicalLoader,
		}, nil
	}
	prepareInstallerBaseVersionHook = func(string) (version.Installation, error) {
		return version.Installation{}, nil
	}
	runInstallerBaseInstall = func(*instanceBackend, context.Context, Instance, version.Installation, float64) (installArtifacts, error) {
		return installArtifacts{}, nil
	}
	javaCalled := false
	s.installJava = func(string, string, string) (string, error) {
		javaCalled = true
		return "", errors.New("旧版安装不应要求 Java")
	}
	processorCalled := false
	runForgeProcessors = func(context.Context, string, loader.ForgeInstallPlan, map[string]string, loader.ProcessorProgress) error {
		processorCalled = true
		return errors.New("旧版安装不应执行 processor")
	}
	var planSeen loader.ForgeInstallPlan
	planForgeInstall = func(ctx context.Context, kind loader.Kind, root, installerPath, minecraftJar string, selector *source.Selector) (loader.ForgeInstallPlan, *loader.Error) {
		plan, planErr := originalPlanForgeInstall(ctx, kind, root, installerPath, minecraftJar, selector)
		planSeen = plan
		return plan, planErr
	}
	var libraryPlan download.TransferPlan
	runLoaderInstallPlan = func(s *instanceBackend, _ context.Context, _ string, plan download.TransferPlan, _, _ float64) error {
		if len(plan.Items) == 0 {
			return nil
		}
		libraryPlan = plan
		for _, entry := range plan.Items {
			target, resolveErr := artifact.ResolveInsideRoot(s.root, entry.TargetRelPath)
			if resolveErr != nil {
				return resolveErr
			}
			if mkErr := os.MkdirAll(filepath.Dir(target), 0o755); mkErr != nil {
				return mkErr
			}
			if writeErr := os.WriteFile(target, []byte("downloaded:"+entry.SourceURI), 0o644); writeErr != nil {
				return writeErr
			}
		}
		return nil
	}

	if err := s.installInstallerLoader(context.Background(), item, loader.KindForge); err != nil {
		t.Fatalf("旧版 Forge 安装失败：%v", err)
	}
	if requestedLoaderVersion != "10.13.4.1614" {
		t.Fatalf("PrepareInstaller 应收到历史别名，实际 %q", requestedLoaderVersion)
	}
	if javaCalled {
		t.Fatal("旧版 Forge（install + versionInfo）不应解析 Java")
	}
	if processorCalled {
		t.Fatal("旧版 Forge 不应执行 processor")
	}
	if !planSeen.Legacy || planSeen.VersionID != canonicalID || planSeen.LoaderVersion != canonicalLoader {
		t.Fatalf("旧版计划 = %+v", planSeen)
	}
	if len(planSeen.Processors) != 0 || len(planSeen.ExtractedArtifacts) != 1 || planSeen.ExtractedArtifacts[0] != universalRel {
		t.Fatalf("旧版计划产物异常：%+v", planSeen)
	}
	if len(libraryPlan.Items) != 1 || libraryPlan.Items[0].TargetRelPath != launchRel {
		t.Fatalf("依赖下载计划 = %+v", libraryPlan)
	}
	for _, entry := range libraryPlan.Items {
		if entry.TargetRelPath == universalRel {
			t.Fatalf("已由安装器解出的 universal jar 不应进入下载计划：%+v", entry)
		}
	}

	// 缓存中的文件：安装器解出的 universal 与 stub 下载的库。
	universalAbs := filepath.Join(s.root, filepath.FromSlash(universalRel))
	if body, readErr := os.ReadFile(universalAbs); readErr != nil || string(body) != string(universalBytes) {
		t.Fatalf("缓存 universal = %q, %v", body, readErr)
	}
	if body, readErr := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(launchRel))); readErr != nil || !strings.HasPrefix(string(body), "downloaded:") {
		t.Fatalf("缓存依赖库 = %q, %v", body, readErr)
	}

	// 清单：版本 JSON、universal 与官方依赖都进入 library/versionJson 组。
	manifest, found, readErr := core.ReadManifest(s.root, canonicalID)
	if readErr != nil || !found {
		t.Fatalf("读取缓存核心清单失败：found=%v err=%v", found, readErr)
	}
	expectedIdentity, identityErr := core.NewIdentity(core.KindForge, "1.7.10", canonicalLoader)
	if identityErr != nil {
		t.Fatal(identityErr)
	}
	if manifest.Identity != expectedIdentity.String() || manifest.LoaderVersion != canonicalLoader ||
		manifest.MCVersion != "1.7.10" || manifest.VersionID != canonicalID {
		t.Fatalf("清单身份未使用规范化加载器版本：%+v", manifest)
	}
	groups := map[string]string{}
	for _, file := range manifest.Files {
		groups[file.Path] = file.Group
	}
	versionJSONRel := "loaders/" + canonicalID + "/" + canonicalID + ".json"
	if groups[versionJSONRel] != core.GroupVersionJSON {
		t.Fatalf("清单缺少版本 JSON：%v", groups)
	}
	for _, rel := range []string{universalRel, launchRel} {
		if groups[rel] != core.GroupLibrary {
			t.Fatalf("清单缺少依赖库 %s（或分组错误）：%v", rel, groups)
		}
	}
	report, verifyErr := core.VerifyManifest(s.root, manifest, core.VerifyFast)
	if verifyErr != nil || !report.Complete() {
		t.Fatalf("缓存核心清单校验失败：%+v %v", report, verifyErr)
	}

	// 实例自己的 core 同样物化了版本 JSON、universal 与依赖库。
	instanceCore := filepath.Join(s.root, "instances", item.ID, "core")
	for _, rel := range []string{universalRel, launchRel, versionJSONRel} {
		if info, statErr := os.Stat(filepath.Join(instanceCore, filepath.FromSlash(rel))); statErr != nil || !info.Mode().IsRegular() {
			t.Fatalf("实例 core 缺少 %s：%v", rel, statErr)
		}
	}
	if body, readErr := os.ReadFile(filepath.Join(instanceCore, filepath.FromSlash(universalRel))); readErr != nil || string(body) != string(universalBytes) {
		t.Fatalf("实例 core universal = %q, %v", body, readErr)
	}
	var writtenVersion map[string]any
	if body, readErr := os.ReadFile(filepath.Join(instanceCore, filepath.FromSlash(versionJSONRel))); readErr != nil {
		t.Fatal(readErr)
	} else if jsonErr := json.Unmarshal(body, &writtenVersion); jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if writtenVersion["id"] != canonicalID || writtenVersion["mainClass"] != "net.minecraft.launchwrapper.Launch" {
		t.Fatalf("实例 core 中的版本 JSON 异常：%v", writtenVersion)
	}

	// 实例记录归一化为真实 Maven 版本；后续安装快速路径按规范版本命中清单。
	listed, listErr := s.ListInstances()
	if listErr != nil {
		t.Fatal(listErr)
	}
	var stored *Instance
	for index := range listed.Items {
		if listed.Items[index].ID == item.ID {
			stored = &listed.Items[index]
			break
		}
	}
	if stored == nil || stored.VersionID != canonicalID || stored.LoaderVersion != canonicalLoader {
		t.Fatalf("实例未记录规范加载器版本：%+v", stored)
	}
	if fastID, reusable := s.installedVersionID(loader.KindForge, "1.7.10", canonicalLoader); !reusable || fastID != canonicalID {
		t.Fatalf("规范化后应可复用已安装核心：id=%q reusable=%v", fastID, reusable)
	}
	if _, reusable := s.installedVersionID(loader.KindForge, "1.7.10", "10.13.4.1614"); reusable {
		t.Fatal("短别名不应再对应另一个清单目录")
	}
}
