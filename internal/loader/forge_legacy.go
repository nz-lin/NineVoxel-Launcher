package loader

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/source"
)

// 本文件实现旧版 Forge 安装器的规划路径。
//
// 1.7.10/1.8.9/1.9.4 等旧安装器只有 install_profile.json，格式是
// `install`（安装目标与内嵌 universal jar 的位置）+ `versionInfo`（完整旧版本
// JSON），没有 `spec`、没有独立 version.json，也没有 processor。安装时只做两件事：
//
//	1. 把安装器里的 universal jar 解出到官方 Maven 路径并校验 SHA-1；
//	2. 把 versionInfo 的 Maven 坐标库补全官方下载信息，下载后写入版本 JSON。
//
// 不执行安装器 Java 代码，也不依赖 processor。

const (
	// 旧版 versionInfo 的库缺省来自 Mojang 的库仓库；Forge 自己的构建来自 Forge Maven。
	forgeLegacyDefaultLibraryBase = minecraftLibrariesBase
	forgeLegacyDefaultForgeBase   = forgeMavenBase
	// 旧版安装器内嵌的 universal jar 允许上限；1.7.10 约 3 MB，留出充足余量。
	forgeLegacyUniversalMaxBytes = 64 << 20
	// 与 processor 数量上限一样，拒绝畸形 profile 声明无上限的库条目。
	forgeLegacyMaxLibraries = 512
)

// forgeLegacyInstall 是旧版 install_profile.json 的 install 段。
type forgeLegacyInstall struct {
	ProfileName string `json:"profileName"`
	Target      string `json:"target"`
	Path        string `json:"path"`
	Version     string `json:"version"`
	FilePath    string `json:"filePath"`
	Minecraft   string `json:"minecraft"`
}

// presentJSON 判断一个 JSON 字段是否存在且不是 null。
func presentJSON(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

// forgeLoaderVersionFromVersionID 从规范的加载器版本目录名反推加载器版本值。
//
// 用于现代格式：version.json 的 id 必须与加载器版本一致，否则安装出的清单目录
// 会与 loader.VersionID 的推导结果不同，后续安装复用与卸载清理都会找不到它。
func forgeLoaderVersionFromVersionID(kind Kind, mc, versionID string) (string, bool) {
	var prefix string
	switch kind {
	case KindForge:
		prefix = mc + "-forge-"
		// 部分官方安装器（如 1.20.3-49.0.2）的 version.json 使用无连字符的
		// "1.20.3-forge49.0.2"；启动器写入磁盘时仍统一为规范目录名。
		if strings.HasPrefix(versionID, mc+"-forge") && !strings.HasPrefix(versionID, prefix) {
			prefix = mc + "-forge"
		}
	case KindNeoForge:
		if mc == "1.20.1" {
			prefix = mc + "-forge-"
		} else {
			prefix = "neoforge-"
		}
	default:
		return "", false
	}
	if !strings.HasPrefix(versionID, prefix) {
		return "", false
	}
	version, err := validateLoaderVersion(strings.TrimPrefix(versionID, prefix))
	if err != nil || version == "" {
		return "", false
	}
	computed, err := VersionID(kind, mc, version)
	if err != nil {
		return "", false
	}
	if computed != versionID && versionID != mc+"-forge"+version {
		return "", false
	}
	return version, true
}

// legacyMavenCoordinateParts 拆分不带 classifier 的 Maven 坐标，并返回原始版本段。
func legacyMavenCoordinateParts(coordinate string) (group, artifact, version string, ok bool) {
	value := strings.TrimSpace(coordinate)
	if separator := strings.LastIndex(value, "@"); separator > 0 {
		value = value[:separator]
	}
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// sameLegacyMavenCoordinate 比较两个坐标（忽略可能存在的 @扩展名）。
func sameLegacyMavenCoordinate(left, right string) bool {
	strip := func(value string) string {
		value = strings.TrimSpace(value)
		if separator := strings.LastIndex(value, "@"); separator > 0 {
			value = value[:separator]
		}
		return value
	}
	return strip(left) != "" && strip(left) == strip(right)
}

// planLegacyForgeInstall 解析旧版 Forge 安装器并生成可执行计划。
//
// 旧流程的输出：
//   - 安装器内的 universal jar 在规划阶段就安全解出到 libraries/... 并校验 SHA-1，
//     路径记入 ExtractedArtifacts（不进 Libraries 下载计划，避免重复下载）；
//   - versionInfo 的每个库补全 downloads.artifact / downloads.classifiers，写回
//     plan.VersionJSON；需要下载的官方库进入 Libraries；
//   - plan.VersionID 与 versionInfo.id 统一为规范的加载器版本目录名。
func planLegacyForgeInstall(ctx context.Context, kind Kind, root string, profile forgeInstallProfile, files []*zip.File, selector *source.Selector) (ForgeInstallPlan, *Error) {
	if kind != KindForge {
		return ForgeInstallPlan{}, installerError("该加载器版本使用旧的安装格式，暂不支持。", false)
	}
	install := profile.Install
	if install == nil {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器缺少安装配置。", false)
	}
	installPath := strings.TrimSpace(install.Path)
	entryName := strings.TrimSpace(install.FilePath)
	if installPath == "" || entryName == "" || strings.TrimSpace(install.Minecraft) == "" {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的安装配置不完整。", false)
	}
	mc, mcErr := validateMinecraftVersion(install.Minecraft)
	if mcErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器声明的 Minecraft 版本无效。", false)
	}
	universalRelative, pathErr := mavenArtifactPath(installPath)
	if pathErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的加载器坐标无效。", false)
	}
	_, _, coordinateVersion, partsOK := legacyMavenCoordinateParts(installPath)
	if !partsOK {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的加载器版本与 Minecraft 版本不一致，文件可能已损坏。", false)
	}
	rawLoaderVersion := coordinateVersion
	if strings.HasPrefix(coordinateVersion, mc+"-") {
		rawLoaderVersion = strings.TrimPrefix(coordinateVersion, mc+"-")
	} else if strings.Contains(coordinateVersion, "-") {
		// 带连字符的版本段属于现代 "<mc>-<loader>" 坐标；若前缀不是当前 MC，
		// 仍是版本不匹配，不能把别的游戏版本的 Forge 安装器当成旧短坐标。
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的加载器版本与 Minecraft 版本不一致，文件可能已损坏。", false)
	}
	loaderVersion, versionErr := validateLoaderVersion(rawLoaderVersion)
	if versionErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的加载器版本无效，文件可能已损坏。", false)
	}
	versionID, idErr := VersionID(KindForge, mc, loaderVersion)
	if idErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的版本标识无效，文件可能已损坏。", false)
	}
	if normalizedEntry, entryErr := artifact.ValidateRelativePath(entryName); entryErr != nil ||
		normalizedEntry != entryName || strings.HasPrefix(entryName, "/") || strings.ContainsAny(entryName, `\:`) {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器引用的内嵌文件路径无效，文件可能已损坏。", false)
	}

	var document forgeVersionDocument
	if jsonErr := json.Unmarshal(profile.VersionInfo, &document); jsonErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本描述格式不正确。", false)
	}
	documentID := strings.TrimSpace(document.ID)
	inheritsFrom := strings.TrimSpace(document.InheritsFrom)
	// 1.6.1 的旧版 versionInfo.id 是 "Forge8.9.0.775"（不含 MC 前缀），
	// 但它与 install.target 完全一致；用安装目标绑定版本，避免误放行其它版本。
	matchesInstallTarget := strings.TrimSpace(install.Target) != "" &&
		strings.EqualFold(documentID, strings.TrimSpace(install.Target))
	matchesMinecraft := strings.HasPrefix(documentID, mc)
	if documentID == "" ||
		(inheritsFrom == "" && !matchesMinecraft && !matchesInstallTarget) ||
		(inheritsFrom != "" && inheritsFrom != mc) {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本描述与 Minecraft 版本不一致，文件可能已损坏。", false)
	}
	if len(document.Libraries) == 0 {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本描述缺少依赖库，文件可能已损坏。", false)
	}
	if len(document.Libraries) > forgeLegacyMaxLibraries {
		return ForgeInstallPlan{}, installerError("旧版加载器的依赖库数量异常，文件可能已损坏。", false)
	}
	var rawVersion map[string]json.RawMessage
	if jsonErr := json.Unmarshal(profile.VersionInfo, &rawVersion); jsonErr != nil || rawVersion == nil {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本描述格式不正确。", false)
	}
	var rawLibraries []json.RawMessage
	if jsonErr := json.Unmarshal(rawVersion["libraries"], &rawLibraries); jsonErr != nil || len(rawLibraries) != len(document.Libraries) {
		return ForgeInstallPlan{}, installerError("旧版加载器的依赖库列表格式不正确，文件可能已损坏。", false)
	}

	universalIndex := -1
	for index, library := range document.Libraries {
		if sameLegacyMavenCoordinate(library.Name, installPath) {
			universalIndex = index
			break
		}
	}
	if universalIndex < 0 {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器缺少加载器本体的依赖声明，文件可能已损坏。", false)
	}
	universalLibrary := document.Libraries[universalIndex]
	universalURLs := legacyUniversalSourceURLs(universalLibrary, installPath, selector)
	if len(universalURLs) == 0 {
		return ForgeInstallPlan{}, installerError("旧版加载器安装器的加载器下载地址无效，文件可能已损坏。", false)
	}
	// 安装器 ZIP 本身已经过官方 SHA-1 校验。其内嵌 universal 是权威输入，
	// 不能要求它与另一个 Maven classifier 的哈希一致：1.8/1.8.8 的官方文件
	// 恰好不同封装。这里不请求远程 universal.sha1，直接计算内嵌文件的实际
	// SHA-1 写回版本描述；下载计划已排除该文件，不会把远程不同哈希用于落盘。
	universalSHA1, universalDownloadURL := "", universalURLs[0]
	var universalSHAErr *Error
	targetRel := artifact.DirLibraries + "/" + universalRelative
	targetAbsolute, targetErr := artifact.ResolveInsideRoot(root, targetRel)
	if targetErr != nil {
		return ForgeInstallPlan{}, installerError("加载器缓存路径无效。", false)
	}
	universalSize, extractedSHA1, extractErr := extractLegacyUniversalJar(files, entryName, targetAbsolute, "")
	if extractErr != nil {
		return ForgeInstallPlan{}, extractErr
	}
	universalSHA1 = extractedSHA1

	plan := ForgeInstallPlan{
		Root:               root,
		VersionID:          versionID,
		MCVersion:          mc,
		LoaderVersion:      loaderVersion,
		Legacy:             true,
		VersionJSON:        nil,
		ExtractedArtifacts: []string{targetRel},
		GameLibraries:      LegacyFMLGameLibraries(mc),
	}

	normalizedLibraries := make([]json.RawMessage, 0, len(document.Libraries))
	seenTargets := make(map[string]struct{}, len(document.Libraries)+4)
	seenTargets[targetRel] = struct{}{}
	for index, library := range document.Libraries {
		name := strings.TrimSpace(library.Name)
		if name == "" {
			return ForgeInstallPlan{}, installerError("旧版加载器的依赖库缺少坐标，文件可能已损坏。", false)
		}
		var object map[string]json.RawMessage
		if jsonErr := json.Unmarshal(rawLibraries[index], &object); jsonErr != nil || object == nil {
			return ForgeInstallPlan{}, installerError("旧版加载器的依赖库格式不正确，文件可能已损坏。", false)
		}
		if !legacyLibraryApplies(library.Rules) {
			// 保留原始声明（含 rules），但当前平台不生成下载项，也不构造
			// 它在本平台并不存在的基库/分类器路径。
			normalizedLibraries = append(normalizedLibraries, rawLibraries[index])
			continue
		}
		relative, relativeErr := mavenArtifactPath(name)
		if relativeErr != nil {
			return ForgeInstallPlan{}, installerError("旧版加载器的依赖库坐标无效，文件可能已损坏。", false)
		}
		isUniversal := index == universalIndex
		baseDefault := forgeLegacyDefaultLibraryBase
		if isUniversal {
			baseDefault = forgeLegacyDefaultForgeBase
		}
		existingArtifact := forgeLibraryArtifact{}
		if library.Downloads != nil && library.Downloads.Artifact != nil {
			existingArtifact = *library.Downloads.Artifact
		}
		downloads := make(map[string]json.RawMessage)
		if existing, exists := object["downloads"]; exists && presentJSON(existing) {
			_ = json.Unmarshal(existing, &downloads)
		}
		if downloads == nil {
			downloads = make(map[string]json.RawMessage)
		}
		// 旧版 Forge 的 versionInfo 为 Mojang 继承库只保留了 name/natives，
		// 没有 artifact。声明了 natives 的库只能取当前平台分类器；把它当作
		// 普通基库会虚构出不存在的 lwjgl-platform-2.9.0.jar 并请求其校验和。
		isNative := !isUniversal && len(library.Natives) > 0
		if isNative {
			delete(downloads, "artifact")
		} else {
			var artifactURL, sha1Value string
			var size int64
			if isUniversal {
				// 版本 JSON 声明的是 classpath 期望的裸 jar 目标路径，但官方文件与
				// 校验和来自 `-universal.jar`；两者哈希一致，下载计划中不再重复。
				artifactURL, sha1Value, size = universalDownloadURL, universalSHA1, universalSize
			} else {
				var urlErr error
				artifactURL, urlErr = resolveLegacyLibraryURL(firstNonEmpty(existingArtifact.URL, library.URL), relative, baseDefault)
				if urlErr != nil {
					return ForgeInstallPlan{}, installerError("旧版加载器的依赖库下载地址无效，文件可能已损坏。", false)
				}
				if validationErr := validateDownloadTarget(artifactURL, selector); validationErr != nil {
					return ForgeInstallPlan{}, installerError("旧版加载器的依赖库下载地址不在允许的来源列表中。", false)
				}
				// 旧版 versionInfo 大量依赖没有 checksums/downloads.sha1，且其中
				// 一些基库本来就不存在。校验值应按元数据可选，不能反查 `.sha1`。
				sha1Value = strings.ToLower(strings.TrimSpace(existingArtifact.SHA1))
				if !validProfileSHA1(sha1Value) {
					sha1Value = legacyChecksumSHA1(library.Checksums)
				}
				size = existingArtifact.Size
				if size <= 0 {
					size, universalSHAErr = probeLegacyArtifactSize(ctx, artifactURL, selector)
					if universalSHAErr != nil {
						return ForgeInstallPlan{}, universalSHAErr
					}
				}
			}
			normalizedArtifact := forgeLibraryArtifact{Path: relative, URL: artifactURL, SHA1: sha1Value, Size: size}
			encodedArtifact, encodeErr := json.Marshal(normalizedArtifact)
			if encodeErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的依赖库信息无法保存。", false)
			}
			downloads["artifact"] = encodedArtifact
			if !isUniversal {
				plan.Libraries = appendLegacyLibraryItem(plan.Libraries, seenTargets, download.PlanItem{
					ArtifactID:    "loader-library/" + artifact.DirLibraries + "/" + relative,
					TaskType:      download.TaskTypeLibrary,
					SourceURI:     artifactURL,
					TargetRelPath: artifact.DirLibraries + "/" + relative,
					TargetKind:    download.TargetKindShared,
					ExpectedSHA1:  sha1Value,
					ExpectedSize:  size,
				})
			}
		}

		if classifier := legacyNativeClassifier(library.Natives); classifier != "" {
			classifierRelative, classifierPathErr := mavenArtifactPath(name + ":" + classifier)
			if classifierPathErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的本地库坐标无效，文件可能已损坏。", false)
			}
			existingClassifier := forgeLibraryArtifact{}
			if library.Downloads != nil && library.Downloads.Classifiers != nil {
				if entry, exists := library.Downloads.Classifiers[classifier]; exists {
					existingClassifier = entry
				}
			}
			classifierURL, classifierURLErr := resolveLegacyLibraryURL(firstNonEmpty(existingClassifier.URL, library.URL), classifierRelative, baseDefault)
			if classifierURLErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的本地库下载地址无效，文件可能已损坏。", false)
			}
			if validationErr := validateDownloadTarget(classifierURL, selector); validationErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的本地库下载地址不在允许的来源列表中。", false)
			}
			classifierSHA1 := strings.ToLower(strings.TrimSpace(existingClassifier.SHA1))
			if !validProfileSHA1(classifierSHA1) {
				classifierSHA1 = ""
			}
			classifierSize := existingClassifier.Size
			if classifierSize <= 0 {
				classifierSize, universalSHAErr = probeLegacyArtifactSize(ctx, classifierURL, selector)
				if universalSHAErr != nil {
					return ForgeInstallPlan{}, universalSHAErr
				}
			}
			normalizedClassifier := forgeLibraryArtifact{Path: classifierRelative, URL: classifierURL, SHA1: classifierSHA1, Size: classifierSize}
			encodedClassifier, encodeErr := json.Marshal(normalizedClassifier)
			if encodeErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的本地库信息无法保存。", false)
			}
			classifiers := make(map[string]json.RawMessage)
			if existing, exists := downloads["classifiers"]; exists && presentJSON(existing) {
				_ = json.Unmarshal(existing, &classifiers)
			}
			if classifiers == nil {
				classifiers = make(map[string]json.RawMessage)
			}
			classifiers[classifier] = encodedClassifier
			encodedClassifiers, classifiersErr := json.Marshal(classifiers)
			if classifiersErr != nil {
				return ForgeInstallPlan{}, installerError("旧版加载器的本地库信息无法保存。", false)
			}
			downloads["classifiers"] = encodedClassifiers
			plan.Libraries = appendLegacyLibraryItem(plan.Libraries, seenTargets, download.PlanItem{
				ArtifactID:    "loader-library/" + artifact.DirLibraries + "/" + classifierRelative,
				TaskType:      download.TaskTypeLibrary,
				SourceURI:     classifierURL,
				TargetRelPath: artifact.DirLibraries + "/" + classifierRelative,
				TargetKind:    download.TargetKindShared,
				ExpectedSHA1:  classifierSHA1,
				ExpectedSize:  classifierSize,
			})
		}

		encodedDownloads, downloadsErr := json.Marshal(downloads)
		if downloadsErr != nil {
			return ForgeInstallPlan{}, installerError("旧版加载器的依赖库信息无法保存。", false)
		}
		object["downloads"] = encodedDownloads
		encodedObject, objectErr := json.Marshal(object)
		if objectErr != nil {
			return ForgeInstallPlan{}, installerError("旧版加载器的依赖库信息无法保存。", false)
		}
		normalizedLibraries = append(normalizedLibraries, encodedObject)
	}

	encodedLibraries, librariesErr := json.Marshal(normalizedLibraries)
	if librariesErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器的依赖库列表无法保存。", false)
	}
	encodedID, idMarshalErr := json.Marshal(versionID)
	if idMarshalErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本标识无法保存。", false)
	}
	// versionInfo.id 是旧安装器的内部命名（如 1.7.10-Forge10.13.4.1614-1.7.10），
	// 与启动器 loader.VersionID 的规范目录不同。这里统一改成规范值，使版本目录、
	// 版本 JSON id、清单 VersionID 与实例 LoaderVersion 完全一致。
	rawVersion["id"] = encodedID
	rawVersion["libraries"] = encodedLibraries
	encodedVersion, versionMarshalErr := json.MarshalIndent(rawVersion, "", "  ")
	if versionMarshalErr != nil {
		return ForgeInstallPlan{}, installerError("旧版加载器的版本描述无法保存。", false)
	}
	plan.VersionJSON = encodedVersion
	return plan, nil
}

// appendLegacyLibraryItem 按目标路径去重追加下载项。
func appendLegacyLibraryItem(items []download.PlanItem, seen map[string]struct{}, item download.PlanItem) []download.PlanItem {
	if _, exists := seen[item.TargetRelPath]; exists {
		return items
	}
	seen[item.TargetRelPath] = struct{}{}
	return append(items, item)
}

// resolveLegacyLibraryURL 把旧版库的 `url`（仓库根）与 Maven 相对路径拼成下载地址。
// `url` 缺失时使用该库的默认官方库源。
func resolveLegacyLibraryURL(rawBase, relative, defaultBase string) (string, error) {
	base := strings.TrimSpace(rawBase)
	if base == "" {
		base = defaultBase
	}
	return resolveMavenArtifactURL(base, relative)
}

// legacyUniversalSourceURLs 返回旧版加载器本体的官方来源候选。
//
// 1.7.10 的 Maven 目录里没有裸 `forge-<version>.jar`，只有带 universal
// classifier 的 `forge-<version>-universal.jar`（安装器内嵌文件与 classpath
// 使用的裸 jar 都是它的内容）。优先请求 `-universal.jar.sha1`，找不到时再
// 试裸 jar，兼容少数以裸 jar 发布的旧版本；已有 downloads.artifact.url 则优先。
func legacyUniversalSourceURLs(library forgeLibraryDocument, installPath string, selector *source.Selector) []string {
	urls := make([]string, 0, 3)
	appendUnique := func(raw string) {
		if raw == "" || validateDownloadTarget(raw, selector) != nil {
			return
		}
		for _, existing := range urls {
			if existing == raw {
				return
			}
		}
		urls = append(urls, raw)
	}
	if library.Downloads != nil && library.Downloads.Artifact != nil {
		appendUnique(strings.TrimSpace(library.Downloads.Artifact.URL))
	}
	for _, suffix := range []string{":universal", ""} {
		relative, err := mavenArtifactPath(installPath + suffix)
		if err != nil {
			continue
		}
		resolved, resolveErr := resolveLegacyLibraryURL(library.URL, relative, forgeLegacyDefaultForgeBase)
		if resolveErr != nil {
			continue
		}
		appendUnique(resolved)
	}
	return urls
}

// legacyChecksumSHA1 从旧版 `checksums` 中取第一个 SHA-1（40 位十六进制）。
// 旧文件有时同时列 SHA-1 与 MD5，这里只接受 SHA-1 长度且可解码的值。
func legacyChecksumSHA1(checksums []string) string {
	for _, checksum := range checksums {
		value := strings.ToLower(strings.TrimSpace(checksum))
		if validProfileSHA1(value) {
			return value
		}
	}
	return ""
}

// legacyNativeClassifier 按当前平台解析旧式 natives 映射（支持 `${arch}`）。
func legacyNativeClassifier(natives map[string]string) string {
	if len(natives) == 0 {
		return ""
	}
	osName := "linux"
	switch runtime.GOOS {
	case "windows":
		osName = "windows"
	case "darwin":
		osName = "osx"
	}
	classifier := strings.TrimSpace(natives[osName])
	if classifier == "" {
		return ""
	}
	arch := "64"
	if runtime.GOARCH == "386" {
		arch = "32"
	}
	return strings.ReplaceAll(classifier, "${arch}", arch)
}

// legacyLibraryApplies 按旧版 versionInfo 的 rules 判断当前平台是否需要该库。
// 规则顺序与 Minecraft 一致：有匹配规则时以最后一条的 action 为准；只写了
// 其它平台 allow 的库，在当前平台默认不适用。
func legacyLibraryApplies(rules []forgeLibraryRule) bool {
	if len(rules) == 0 {
		return true
	}
	allowed := false
	for _, rule := range rules {
		if !legacyLibraryRuleMatches(rule) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rule.Action)) {
		case "allow":
			allowed = true
		case "disallow":
			allowed = false
		}
	}
	return allowed
}

func legacyLibraryRuleMatches(rule forgeLibraryRule) bool {
	// 启动器不提供自定义分辨率等 features，带 feature 条件的规则不命中。
	if len(rule.Features) > 0 {
		return false
	}
	if rule.OS == nil {
		return true
	}
	osName := "linux"
	switch runtime.GOOS {
	case "windows":
		osName = "windows"
	case "darwin":
		osName = "osx"
	}
	if declared := strings.ToLower(strings.TrimSpace(rule.OS.Name)); declared != "" && declared != osName {
		return false
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "386":
		arch = "x86"
	}
	if declared := strings.ToLower(strings.TrimSpace(rule.OS.Arch)); declared != "" && declared != arch {
		return false
	}
	// 旧版 macOS 规则用系统版本正则（例如 ^10\.5\.\d$）区分不同 native。
	// 当前没有可靠的跨平台系统版本输入；带版本条件时保守视为不匹配。
	return strings.TrimSpace(rule.OS.Version) == ""
}

// probeLegacyArtifactSize 通过 HEAD/Range 探测官方库文件大小。
func probeLegacyArtifactSize(ctx context.Context, artifactURL string, selector *source.Selector) (int64, *Error) {
	size, sizeErr := probeMetadataFileSize(ctx, artifactURL, selector)
	if sizeErr != nil || size <= 0 {
		return 0, installerError("无法获取旧版 Forge 加载器文件的文件大小，请检查网络后重试。", true)
	}
	return size, nil
}

// extractLegacyUniversalJar 流式解出安装器内嵌的 jar 到缓存并返回实际 SHA-1。
// expectedSHA1 非空时必须在提交前匹配（spec 0 内嵌 Maven 库的声明值）；旧版
// universal 不传声明哈希，因为远程 classifier 与安装器内嵌文件并不总是相同。
// 目标路径由已校验的 Maven 坐标推导，不使用安装器内的文件名拼目标路径。
func extractLegacyUniversalJar(files []*zip.File, entryName, targetAbsolute, expectedSHA1 string) (int64, string, *Error) {
	var entry *zip.File
	for _, file := range files {
		if file.Name == entryName {
			entry = file
			break
		}
	}
	if entry == nil || entry.FileInfo().IsDir() || entry.UncompressedSize64 == 0 {
		return 0, "", installerError("官方安装器缺少内嵌的加载器文件，文件可能已损坏。", false)
	}
	if entry.UncompressedSize64 > forgeLegacyUniversalMaxBytes {
		return 0, "", installerError("官方安装器内的加载器文件超出允许大小，文件可能已损坏。", false)
	}
	if mkErr := os.MkdirAll(filepath.Dir(targetAbsolute), 0o755); mkErr != nil {
		return 0, "", installerError("无法创建加载器缓存目录。", false)
	}
	reader, openErr := entry.Open()
	if openErr != nil {
		return 0, "", installerError("无法读取官方安装器内的加载器文件。", false)
	}
	defer reader.Close()
	temp, createErr := os.CreateTemp(filepath.Dir(targetAbsolute), ".forge-universal-*")
	if createErr != nil {
		return 0, "", installerError("无法写入加载器缓存文件。", false)
	}
	tempPath := temp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()
	hasher := sha1.New()
	written, copyErr := io.Copy(io.MultiWriter(temp, hasher), io.LimitReader(reader, forgeLegacyUniversalMaxBytes+1))
	syncErr := temp.Sync()
	closeErr := temp.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		return 0, "", installerError("写入加载器缓存文件失败，请检查磁盘空间后重试。", true)
	}
	if written == 0 || written > forgeLegacyUniversalMaxBytes {
		return 0, "", installerError("官方安装器内的加载器文件大小异常，文件可能已损坏。", false)
	}
	actualSHA1 := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA1 != "" && !strings.EqualFold(actualSHA1, expectedSHA1) {
		return 0, "", installerError("官方安装器内的加载器文件校验失败，文件可能已损坏。", false)
	}
	if chmodErr := os.Chmod(tempPath, 0o644); chmodErr != nil {
		return 0, "", installerError("设置加载器缓存文件权限失败。", false)
	}
	if renameErr := os.Rename(tempPath, targetAbsolute); renameErr != nil {
		return 0, "", installerError("无法提交加载器缓存文件。", false)
	}
	committed = true
	return written, actualSHA1, nil
}
