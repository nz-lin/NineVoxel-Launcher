package instance

import (
	"context"
	"errors"
	"os"
	"strings"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
)

// ensureLegacyForgeRuntimeArtifacts 为旧版 Forge 清单补回运行时仍需要的加载器
// 文件（universal、fmlcore 等）。
//
// 历史版本曾把 install_profile 中未出现在 version.json 的库一律当作安装期素材，
// 导致旧实例的清单缺少 FML 在运行期按 libraryDirectory 查找的 jar。这里只在
// 明确缺少这些文件的实例上重算一次安装计划，把缺失且可下载的运行时库补进
// 下载缓存、实例核心与清单；其它实例不做任何额外网络或磁盘操作。
func (s *InstanceService) ensureLegacyForgeRuntimeArtifacts(
	ctx context.Context,
	instanceID, mcVersion, loaderKind, loaderVersion, versionID string,
) (bool, error) {
	kind := loader.Kind(strings.TrimSpace(loaderKind))
	if kind != loader.KindForge || strings.TrimSpace(loaderVersion) == "" {
		return false, nil
	}
	if !forgeNeedsRuntimeArtifactCheck(mcVersion) {
		return false, nil
	}
	coreRoot, rootErr := s.instanceCoreRootFor(instanceID)
	if rootErr != nil {
		return false, rootErr
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil || !found {
		return false, nil
	}
	listed := make(map[string]struct{}, len(manifest.Files))
	for _, file := range manifest.Files {
		listed[file.Path] = struct{}{}
	}
	// 只把两类历史缺口作为触发条件，避免每次启动都重算安装计划。
	suspects := forgeRuntimeSuspects(mcVersion, loaderVersion)
	needsRepair := false
	for _, relative := range suspects {
		if _, exists := listed[relative]; !exists {
			needsRepair = true
			break
		}
		absolute, pathErr := managedPath(coreRoot, relative)
		if pathErr != nil {
			continue
		}
		if info, statErr := os.Stat(absolute); statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			needsRepair = true
			break
		}
	}
	if !needsRepair {
		return false, nil
	}

	installer, appErr := prepareLoaderInstaller(ctx, kind, mcVersion, loaderVersion, s.sourceSelector())
	if appErr != nil {
		return false, errors.New(appErr.Message)
	}
	vanillaJar, jarErr := vanillaClientJarPath(s.root, mcVersion)
	if jarErr != nil {
		return false, jarErr
	}
	plan, planErr := loader.PlanForgeInstall(ctx, kind, s.root, installer.InstallerPath, vanillaJar, s.sourceSelector())
	if planErr != nil {
		return false, errors.New(planErr.Message)
	}
	defer cleanupForgeInstall(plan)

	missing := make([]download.PlanItem, 0, 8)
	extractedMissing := make([]string, 0, 2)
	seen := make(map[string]struct{}, len(plan.Libraries))
	for _, item := range plan.Libraries {
		relative := strings.TrimSpace(item.TargetRelPath)
		if relative == "" {
			continue
		}
		if _, duplicate := seen[relative]; duplicate {
			continue
		}
		seen[relative] = struct{}{}
		if _, exists := listed[relative]; exists {
			continue
		}
		absolute, pathErr := managedPath(coreRoot, relative)
		if pathErr == nil {
			if info, statErr := os.Stat(absolute); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
				continue
			}
		}
		if strings.TrimSpace(item.SourceURI) == "" || item.ExpectedSize <= 0 {
			return false, errors.New("加载器运行库缺少下载信息，请重新安装对应版本的 Forge")
		}
		missing = append(missing, item)
	}
	// Forge 1.13–1.16.5 的 universal 是安装器内嵌库，规划阶段已经解到共享
	// 缓存，不在 plan.Libraries 的远程下载项里；它同样需要补进实例核心。
	extractedSeen := make(map[string]struct{}, len(plan.ExtractedArtifacts))
	for _, item := range plan.ExtractedArtifacts {
		relative := strings.TrimSpace(item)
		if relative == "" {
			continue
		}
		if _, duplicate := extractedSeen[relative]; duplicate {
			continue
		}
		extractedSeen[relative] = struct{}{}
		absolute, pathErr := managedPath(coreRoot, relative)
		if pathErr == nil {
			if info, statErr := os.Stat(absolute); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
				continue
			}
		}
		extractedMissing = append(extractedMissing, relative)
	}
	if len(missing) == 0 && len(extractedMissing) == 0 {
		return false, nil
	}
	if len(missing) > 0 {
		repairPlan := download.TransferPlan{
			VersionID: versionID,
			PlanHash:  plan.VersionID + "-runtime-repair",
			Items:     missing,
		}
		if runErr := repairDownloadRunner(s, ctx, instanceID, repairPlan, 0, 1); runErr != nil {
			return false, runErr
		}
	}
	changed := false
	for _, relative := range extractedMissing {
		if copyErr := core.CopyFile(s.root, coreRoot, relative); copyErr != nil {
			return changed, copyErr
		}
		changed = true
		if _, exists := listed[relative]; !exists {
			entry, entryErr := core.NewManifestFile(coreRoot, relative, core.GroupLibrary)
			if entryErr != nil {
				return changed, entryErr
			}
			manifest.Files = append(manifest.Files, entry)
			listed[relative] = struct{}{}
		}
	}
	for _, item := range missing {
		relative := item.TargetRelPath
		if copyErr := core.CopyFile(s.root, coreRoot, relative); copyErr != nil {
			return changed, copyErr
		}
		changed = true
		if _, exists := listed[relative]; !exists {
			entry, entryErr := core.NewManifestFile(coreRoot, relative, core.GroupLibrary)
			if entryErr != nil {
				return changed, entryErr
			}
			manifest.Files = append(manifest.Files, entry)
			listed[relative] = struct{}{}
		}
	}
	if changed {
		if writeErr := core.WriteManifest(coreRoot, manifest); writeErr != nil {
			return false, writeErr
		}
		// 共享缓存清单同步更新，避免后续重建/修复再次按旧清单覆盖实例清单。
		_ = core.WriteManifest(s.root, manifest)
	}
	return changed, nil
}

func forgeNeedsRuntimeArtifactCheck(mcVersion string) bool {
	return compareMinecraftVersion(mcVersion, "1.13") >= 0
}

// forgeRuntimeSuspects 返回该 Forge 版本历史上可能漏记的运行期文件路径。
func forgeRuntimeSuspects(mcVersion, loaderVersion string) []string {
	version := strings.TrimSpace(mcVersion) + "-" + strings.TrimSpace(loaderVersion)
	// loaderVersion 在部分旧清单中已带 MC 前缀，避免重复拼接。
	if strings.HasPrefix(strings.TrimSpace(loaderVersion), strings.TrimSpace(mcVersion)+"-") {
		version = strings.TrimSpace(loaderVersion)
	}
	if compareMinecraftVersion(mcVersion, "1.17") < 0 {
		return []string{
			"libraries/net/minecraftforge/forge/" + version + "/forge-" + version + "-universal.jar",
		}
	}
	if compareMinecraftVersion(mcVersion, "1.20.3") < 0 {
		return []string{
			"libraries/net/minecraftforge/fmlcore/" + version + "/fmlcore-" + version + ".jar",
		}
	}
	return nil
}

// compareMinecraftVersion 比较 1.x 正式版本号（只取开头数字段）。
func compareMinecraftVersion(left, right string) int {
	parse := func(value string) []int {
		parts := strings.Split(strings.TrimSpace(value), ".")
		result := make([]int, 0, len(parts))
		for _, part := range parts {
			number := 0
			for _, r := range part {
				if r < '0' || r > '9' {
					break
				}
				number = number*10 + int(r-'0')
			}
			result = append(result, number)
		}
		return result
	}
	a := parse(left)
	b := parse(right)
	for index := 0; index < len(a) || index < len(b); index++ {
		av, bv := 0, 0
		if index < len(a) {
			av = a[index]
		}
		if index < len(b) {
			bv = b[index]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}
