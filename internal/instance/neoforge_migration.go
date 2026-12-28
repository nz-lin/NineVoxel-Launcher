package instance

import (
	"errors"
	"os"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/loader"
)

// upgradeLegacyNeoForgeRuntime 给旧版清单补记 NeoForge universal 运行库。
//
// 旧版本把 universal 只当作安装期素材，已安装实例的清单因此没有它，实例 core
// 也没有被物化。新版 FML 在 ClassLoader 中寻找该 jar，只补 classpath 声明仍会失败。
// 这里在首次启动/修复时从下载缓存复制一次并更新清单；文件在实例 core 中已存在
// 但清单漏记时则只补清单，不重新下载。普通实例和非旧 NeoForge 清单是空操作。
func upgradeLegacyNeoForgeRuntime(root, instanceID, versionID string) (bool, error) {
	coreRoot := instanceCoreRootPackage(root, instanceID)
	manifest, found, err := core.ReadManifest(coreRoot, versionID)
	if err != nil || !found || manifest.LoaderKind != string(loader.KindNeoForge) {
		return false, nil
	}
	relative, valid := neoForgeUniversalLibraryPath(manifest.MCVersion, manifest.LoaderVersion)
	if !valid {
		return false, nil
	}
	changed := false
	universalListed := false
	for _, file := range manifest.Files {
		if file.Path == relative {
			universalListed = true
			break
		}
	}

	if !universalListed {
		target, pathErr := artifact.ResolveInsideRoot(coreRoot, relative)
		if pathErr != nil {
			return false, errors.New("NeoForge 运行库路径无效")
		}
		if info, statErr := os.Stat(target); statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			if copyErr := core.CopyFile(root, coreRoot, relative); copyErr != nil {
				return false, errors.New("NeoForge 主运行库缺失，请检查下载缓存后重试或重新安装 NeoForge")
			}
		}
		entry, fileErr := core.NewManifestFile(coreRoot, relative, core.GroupLibrary)
		if fileErr != nil {
			return false, errors.New("无法登记 NeoForge 主运行库")
		}
		manifest.Files = append(manifest.Files, entry)
		changed = true
	}

	// NeoForge 26.4 beta 的 processor 生成的补丁 jar 缺少 FML 要求的
	// Minecraft-Dists 主属性。先修 jar 内容，再同步清单里的 SHA-256，避免
	// 启动校验把刚修好的文件判成损坏。
	patchedRelative, patchedValid := neoForgePatchedClientPath(manifest.LoaderVersion)
	if patchedValid {
		patchedAbs, resolveErr := artifact.ResolveInsideRoot(coreRoot, patchedRelative)
		if resolveErr == nil {
			if info, statErr := os.Stat(patchedAbs); statErr == nil && info.Mode().IsRegular() {
				patchedChanged, manifestErr := loader.EnsureNeoForgePatchedManifest(coreRoot, manifest.LoaderVersion)
				if manifestErr != nil {
					return false, errors.New("NeoForge 补丁客户端清单修复失败，请重新安装 NeoForge")
				}
				entryIndex := -1
				for index, file := range manifest.Files {
					if file.Path == patchedRelative {
						entryIndex = index
						break
					}
				}
				if patchedChanged || entryIndex < 0 {
					group := core.GroupProcessor
					if entryIndex >= 0 {
						group = manifest.Files[entryIndex].Group
					}
					entry, fileErr := core.NewManifestFile(coreRoot, patchedRelative, group)
					if fileErr != nil {
						return false, errors.New("无法登记 NeoForge 补丁客户端")
					}
					if entryIndex >= 0 {
						manifest.Files[entryIndex] = entry
					} else {
						manifest.Files = append(manifest.Files, entry)
					}
					changed = true
				}
			}
		}
	}
	if !changed {
		return false, nil
	}
	if writeErr := core.WriteManifest(coreRoot, manifest); writeErr != nil {
		return false, errors.New("无法更新 NeoForge 安装清单")
	}
	return true, nil
}

func neoForgePatchedClientPath(loaderVersion string) (string, bool) {
	version := strings.TrimSpace(loaderVersion)
	if !safeVersionDirectoryName(version) {
		return "", false
	}
	path, err := artifact.LibraryRelPath(
		"net/neoforged/minecraft-client-patched/" + version + "/minecraft-client-patched-" + version + ".jar",
	)
	return path, err == nil
}
