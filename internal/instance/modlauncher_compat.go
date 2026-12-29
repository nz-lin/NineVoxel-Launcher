package instance

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/launch"
)

// ensureForgeModLauncherCompatibility 为受 Java 8u321+ 影响的 Forge
// 1.16.3–1.16.5 实例准备 ModLauncher 8.1.3。
//
// 旧实例的版本 JSON 和清单仍引用 ModLauncher 8.0.x/8.1.2；启动参数阶段
// 会把 classpath 中的旧版本替换为兼容 jar。这里只负责把兼容 jar 放入
// 实例核心并登记清单，不修改官方版本 JSON，保证现有实例无需重装。
func (s *InstanceService) ensureForgeModLauncherCompatibility(
	ctx context.Context,
	instanceID, versionID string,
) (bool, error) {
	coreRoot, rootErr := s.instanceCoreRootFor(instanceID)
	if rootErr != nil {
		return false, rootErr
	}
	if !launch.ModLauncherCompatibilityNeeded(coreRoot, versionID) {
		return false, nil
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil || !found {
		return false, nil
	}

	relative := launch.ModLauncherCompatRelativePath
	entryIndex := -1
	for index, file := range manifest.Files {
		if file.Path == relative {
			entryIndex = index
			break
		}
	}

	changed := false
	instancePath, pathErr := managedPath(coreRoot, relative)
	if pathErr != nil {
		return false, pathErr
	}
	if !modLauncherCompatFileMatches(instancePath) {
		cachePath, cacheErr := managedPath(s.root, relative)
		if cacheErr != nil || !modLauncherCompatFileMatches(cachePath) {
			plan := download.TransferPlan{
				VersionID: versionID,
				PlanHash:  versionID + "-modlauncher-compat",
				Items: []download.PlanItem{{
					ArtifactID:    "compat/modlauncher-8.1.3",
					TaskType:      download.TaskTypeLibrary,
					SourceURI:     launch.ModLauncherCompatURL,
					TargetRelPath: relative,
					TargetKind:    download.TargetKindShared,
					ExpectedSHA1:  launch.ModLauncherCompatSHA1,
					ExpectedSize:  launch.ModLauncherCompatSize,
				}},
			}
			if runErr := repairDownloadRunner(s, ctx, instanceID, plan, 0, 1); runErr != nil {
				return false, runErr
			}
		}
		if copyErr := core.CopyFile(s.root, coreRoot, relative); copyErr != nil {
			return false, copyErr
		}
		changed = true
	}

	// 始终按当前文件重新构建清单条目，避免清单已有条目但内容过期时
	// 快速核验仍按旧哈希判断。
	entry, entryErr := core.NewManifestFile(coreRoot, relative, core.GroupLibrary)
	if entryErr != nil {
		return changed, entryErr
	}
	if entryIndex < 0 {
		manifest.Files = append(manifest.Files, entry)
		changed = true
	} else if manifest.Files[entryIndex] != entry {
		manifest.Files[entryIndex] = entry
		changed = true
	}

	if changed {
		if writeErr := core.WriteManifest(coreRoot, manifest); writeErr != nil {
			return false, writeErr
		}
		// 同步共享缓存清单，保证后续重建/修复保留兼容文件。
		_ = core.WriteManifest(s.root, manifest)
	}
	return changed, nil
}

// modLauncherCompatFileMatches 使用固定官方 SHA-1 与大小校验兼容 jar。
func modLauncherCompatFileMatches(path string) bool {
	info, statErr := os.Stat(path)
	if statErr != nil || !info.Mode().IsRegular() || info.Size() != launch.ModLauncherCompatSize {
		return false
	}
	body, readErr := os.ReadFile(path)
	if readErr != nil {
		return false
	}
	sum := sha1.Sum(body)
	return hex.EncodeToString(sum[:]) == launch.ModLauncherCompatSHA1
}
