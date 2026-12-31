package loader

import (
	"archive/zip"
	"encoding/json"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/source"
)

// planEmbeddedMavenForgeInstall 解析 1.12.2 这类官方 spec 0 安装器：
// 没有 processors，version.json 中加载器本体的下载 URL 为空，实际文件放在
// 安装器内嵌的 maven/ 目录。安装器 ZIP 已通过官方 SHA-1 校验，因此只需把
// 被引用的内嵌库安全解出并按 version.json 声明再次校验，其余运行库仍从
// 官方地址下载。该格式不需要安装器 Java。
func planEmbeddedMavenForgeInstall(kind Kind, root string, profile forgeInstallProfile, versionBody []byte, files []*zip.File, selector *source.Selector) (ForgeInstallPlan, *Error) {
	if kind != KindForge {
		return ForgeInstallPlan{}, installerError("该加载器版本使用旧的安装格式，暂不支持。", false)
	}
	if strings.TrimSpace(profile.Version) == "" || strings.TrimSpace(profile.Minecraft) == "" {
		return ForgeInstallPlan{}, installerError("官方安装器的安装配置格式异常：缺少版本标识或 Minecraft 版本。", false)
	}
	var document forgeVersionDocument
	if jsonErr := json.Unmarshal(versionBody, &document); jsonErr != nil {
		return ForgeInstallPlan{}, installerError("官方安装器的版本描述格式不正确。", false)
	}
	if strings.TrimSpace(profile.Version) != document.ID || document.InheritsFrom != profile.Minecraft {
		return ForgeInstallPlan{}, installerError("官方安装器的版本标识与 Minecraft 版本不一致，文件可能已损坏。", false)
	}
	loaderVersion, loaderOK := forgeLoaderVersionFromVersionID(KindForge, profile.Minecraft, document.ID)
	if !loaderOK {
		return ForgeInstallPlan{}, installerError("官方安装器的版本标识与加载器版本不一致，文件可能已损坏。", false)
	}
	canonicalVersionID, canonicalErr := VersionID(KindForge, profile.Minecraft, loaderVersion)
	if canonicalErr != nil {
		return ForgeInstallPlan{}, installerError("官方安装器的版本标识无法规范化。", false)
	}

	plan := ForgeInstallPlan{
		Kind:          KindForge,
		Root:          root,
		VersionID:     canonicalVersionID,
		MCVersion:     profile.Minecraft,
		LoaderVersion: loaderVersion,
		VersionJSON:   versionBody,
	}
	extractedList, extractErr := extractEmbeddedVersionLibraries(root, document.Libraries, files)
	if extractErr != nil {
		return ForgeInstallPlan{}, extractErr
	}
	if len(extractedList) == 0 {
		return ForgeInstallPlan{}, installerError("官方安装器没有提供可用的内嵌加载器库，暂不支持该安装格式。", false)
	}
	plan.ExtractedArtifacts = extractedList
	extracted := make(map[string]bool, len(extractedList))
	for _, relative := range extractedList {
		extracted[relative] = true
	}

	seen := make(map[string]bool, len(document.Libraries))
	for _, library := range document.Libraries {
		item, itemErr := loaderLibraryPlanItem(library, selector)
		if itemErr != nil {
			return ForgeInstallPlan{}, itemErr
		}
		if item == nil || extracted[item.TargetRelPath] || seen[item.TargetRelPath] {
			continue
		}
		seen[item.TargetRelPath] = true
		plan.Libraries = append(plan.Libraries, *item)
	}
	return plan, nil
}

// extractEmbeddedVersionLibraries 解出官方安装器 maven/ 目录中、被 version.json
// 以空下载 URL 引用的内嵌库。spec 0 的 1.13–1.16.5 安装器既有 processors，
// 也把版本声明使用的裸加载器 jar 放在 maven/ 中；只跑 processor 只能产出
// *-client.jar，无法替代这个文件。解出时按 version.json 的 SHA-1 校验，
// 目标路径完全由已验证的相对路径推导。
func extractEmbeddedVersionLibraries(root string, libraries []forgeLibraryDocument, files []*zip.File) ([]string, *Error) {
	extracted := make([]string, 0, 1)
	seen := make(map[string]bool, 1)
	for _, library := range libraries {
		if library.Downloads == nil || library.Downloads.Artifact == nil {
			continue
		}
		embedded := library.Downloads.Artifact
		if strings.TrimSpace(embedded.URL) != "" {
			continue
		}
		pathValue := strings.TrimSpace(embedded.Path)
		normalized, pathErr := artifact.ValidateRelativePath(pathValue)
		if pathErr != nil || normalized != pathValue || strings.HasPrefix(pathValue, "/") || strings.ContainsAny(pathValue, `\:`) {
			return nil, installerError("官方安装器内嵌库的路径无效，文件可能已损坏。", false)
		}
		targetRel, targetErr := artifact.LibraryRelPath(normalized)
		if targetErr != nil {
			return nil, installerError("官方安装器内嵌库的路径无效，文件可能已损坏。", false)
		}
		targetAbsolute, resolveErr := artifact.ResolveInsideRoot(root, targetRel)
		if resolveErr != nil {
			return nil, installerError("加载器缓存路径无效，文件可能已损坏。", false)
		}
		if _, _, extractErr := extractLegacyUniversalJar(files, "maven/"+normalized, targetAbsolute, strings.TrimSpace(embedded.SHA1)); extractErr != nil {
			return nil, extractErr
		}
		if !seen[targetRel] {
			seen[targetRel] = true
			extracted = append(extracted, targetRel)
		}
	}
	return extracted, nil
}
