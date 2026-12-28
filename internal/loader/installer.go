package loader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/download"
)

const installerChecksumMaxBytes = 4 << 10

// installerDataRoot 可在测试中替换，避免读写真实用户数据目录。
var installerDataRoot = artifact.DataRoot

// Installer describes a verified official installer and its download plan.
type Installer struct {
	Plan          download.TransferPlan
	InstallerPath string
	VersionID     string
	// LoaderVersion 是解析别名后的规范加载器版本（真实 Maven coordinate 的版本部分）。
	// 例如 Forge 1.7.10 的短别名 10.13.4.1614 会被归一化为 10.13.4.1614-1.7.10。
	LoaderVersion string
}

// PrepareInstaller resolves the official Forge/NeoForge installer, its SHA-1
// checksum and the deterministic cache target. The installer is never executed
// until the download queue has verified the file.
func PrepareInstaller(ctx context.Context, kind Kind, minecraftVersion, loaderVersion string) (Installer, *Error) {
	if kind != KindForge && kind != KindNeoForge {
		return Installer{}, inputError("该加载器不需要官方安装器。")
	}
	mc, err := validateMinecraftVersion(minecraftVersion)
	if err != nil {
		return Installer{}, inputError(err.Error())
	}
	loaderVersion, err = validateLoaderVersion(loaderVersion)
	if err != nil {
		return Installer{}, inputError(err.Error())
	}
	if kind == KindForge {
		if message, unsupported := forgeInstallUnsupported(mc); unsupported {
			return Installer{}, unavailableError(message)
		}
	}
	root, rootErr := installerDataRoot()
	if rootErr != nil {
		return Installer{}, cacheError("无法访问启动器数据目录。")
	}
	installerTarget := func(version string) (versionID, installerURL string, targetErr error) {
		groupPath, coordinate, fileName, id, coordErr := installerCoordinates(kind, mc, version)
		if coordErr != nil {
			return "", "", coordErr
		}
		if kind == KindForge {
			return id, "https://maven.minecraftforge.net/net/minecraftforge/forge/" + coordinate + "/" + fileName, nil
		}
		return id, "https://maven.neoforged.net/releases/net/neoforged/" + groupPath + "/" + coordinate + "/" + fileName, nil
	}
	resolvedVersion := loaderVersion
	expectedID, installerURL, err := installerTarget(resolvedVersion)
	if err != nil {
		return Installer{}, inputError(err.Error())
	}
	fetchChecksum := func(version, url string) ([]byte, error) {
		body, _, fetchErr := fetchMetadataDocument(
			ctx, root, kind, mc, "installer-checksum-"+version,
			url+".sha1", installerChecksumMaxBytes,
		)
		return body, fetchErr
	}
	checksumBody, checksumErr := fetchChecksum(resolvedVersion, installerURL)
	if checksumErr != nil && kind == KindForge {
		var statusErr *metadataHTTPStatusError
		if errors.As(checksumErr, &statusErr) && statusErr.status == http.StatusNotFound {
			// 旧版 Forge 的 promotions 只给短版本名（如 10.13.4.1614），按短名拼出的
			// installer 与 .sha1 都会 404；以官方 Maven 元数据解析真实 coordinate
			// （10.13.4.1614-1.7.10）后再请求一次。元数据不可用或没有对应项时保留
			// 原始错误，不猜测地址。
			if resolved := resolveForgeLoaderVersionAlias(ctx, root, mc, loaderVersion); resolved != resolvedVersion {
				resolvedID, resolvedURL, targetErr := installerTarget(resolved)
				if targetErr == nil {
					resolvedVersion, expectedID, installerURL = resolved, resolvedID, resolvedURL
					checksumBody, checksumErr = fetchChecksum(resolvedVersion, installerURL)
				}
			}
		}
	}
	if checksumErr != nil {
		if kind == KindForge {
			var statusErr *metadataHTTPStatusError
			if errors.As(checksumErr, &statusErr) && statusErr.status == http.StatusNotFound {
				// 官方 Maven 对不存在安装器的旧 coordinate 返回 404；这是
				// 版本能力缺失，不应标成可重试网络错误诱导反复重试。
				return Installer{}, unavailableError("该 Forge 版本没有可用的官方安装器，暂不支持自动安装。")
			}
		}
		return Installer{}, installerError("无法获取官方安装器校验和，请检查网络后重试。", true)
	}
	checksum, err := parseSHA1(checksumBody)
	if err != nil {
		return Installer{}, installerError("官方安装器校验和格式不正确。", false)
	}
	installerSize, sizeErr := probeMetadataFileSize(ctx, installerURL)
	if sizeErr != nil {
		return Installer{}, installerError("无法获取官方安装器文件大小，请检查网络后重试。", true)
	}
	targetRel, targetErr := artifact.ObjectRelPath(artifact.HashAlgorithmSHA1, checksum)
	if targetErr != nil {
		return Installer{}, installerError("官方安装器缓存路径无效。", false)
	}
	installerPath, resolveErr := artifact.ResolveInsideRoot(root, targetRel)
	if resolveErr != nil {
		return Installer{}, installerError("官方安装器缓存路径无效。", false)
	}
	planHash := installerPlanHash(kind, mc, resolvedVersion, checksum)
	return Installer{
		Plan: download.TransferPlan{
			VersionID: expectedID,
			PlanHash:  planHash,
			Items: []download.PlanItem{{
				ArtifactID:    string(kind) + "/installer/" + resolvedVersion,
				TaskType:      download.TaskTypeLoader,
				SourceURI:     installerURL,
				TargetRelPath: targetRel,
				TargetKind:    download.TargetKindShared,
				ExpectedSHA1:  checksum,
				ExpectedSize:  installerSize,
			}},
		},
		InstallerPath: installerPath,
		VersionID:     expectedID,
		LoaderVersion: resolvedVersion,
	}, nil
}

// forgeCatalogUnavailable 返回官方 Maven 不提供可安装 installer 的旧 Forge
// 区间。1.1–1.5.1 的版本目录只有运行库/旧构建，没有可下载的官方安装器；
// 1.5.2 起官方 installer 可用。此判定用于统一预检与目录过滤，避免创建后才
// 在下载阶段反复得到 404。
func forgeCatalogUnavailable(minecraftVersion string) bool {
	parts := strings.Split(strings.TrimSpace(minecraftVersion), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	numbers := make([]int, len(parts))
	for index, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return false
		}
		numbers[index] = value
	}
	patch := 0
	if len(numbers) == 3 {
		patch = numbers[2]
	}
	return numbers[0] == 1 && (numbers[1] < 5 || numbers[1] == 5 && patch <= 1)
}

// forgeInstallUnsupported 返回当前无法完成的 Forge 安装能力边界。
//
// 1.1–1.5.1 是官方 Maven 没有 installer；1.5.2 虽能安装，但 FML 依赖从实例
// 游戏目录下的 lib/ 读取。本启动器目前只有版本核心的 libraries/ 物化流程，
// 尚未实现游戏目录 lib/ 的生命周期，因此明确阻止创建/重试而不是装到一半。
func forgeInstallUnsupported(minecraftVersion string) (string, bool) {
	if forgeCatalogUnavailable(minecraftVersion) {
		return "该 Forge 版本没有可用的官方安装器，暂不支持自动安装。", true
	}
	if strings.TrimSpace(minecraftVersion) == "1.5.2" {
		return "Forge 1.5.2 使用旧版 FML lib 目录，当前启动器暂不支持自动安装。", true
	}
	return "", false
}

func installerCoordinates(kind Kind, minecraftVersion, loaderVersion string) (groupPath, coordinate, fileName, versionID string, err error) {
	versionID, err = VersionID(kind, minecraftVersion, loaderVersion)
	if err != nil {
		return "", "", "", "", err
	}
	switch kind {
	case KindForge:
		coordinate = minecraftVersion + "-" + loaderVersion
		return "", coordinate, "forge-" + coordinate + "-installer.jar", versionID, nil
	case KindNeoForge:
		if minecraftVersion == "1.20.1" {
			coordinate = minecraftVersion + "-" + loaderVersion
			return "forge", coordinate, "forge-" + coordinate + "-installer.jar", versionID, nil
		}
		return "neoforge", loaderVersion, "neoforge-" + loaderVersion + "-installer.jar", versionID, nil
	default:
		return "", "", "", "", errors.New("该加载器不需要官方安装器")
	}
}

func parseSHA1(body []byte) (string, error) {
	for _, field := range strings.Fields(string(body)) {
		field = strings.ToLower(strings.TrimSpace(field))
		if _, value, found := strings.Cut(field, "="); found {
			field = strings.TrimSpace(value)
		}
		if len(field) != 40 {
			continue
		}
		if _, err := hex.DecodeString(field); err != nil {
			continue
		}
		return field, nil
	}
	return "", errors.New("checksum missing")
}

func installerPlanHash(kind Kind, minecraftVersion, loaderVersion, checksum string) string {
	sum := sha256.Sum256([]byte("loader-installer\x00" + string(kind) + "\x00" + minecraftVersion + "\x00" + loaderVersion + "\x00" + checksum))
	return hex.EncodeToString(sum[:16])
}

// installerFailureMessage 把安装器输出归纳成一句可读的失败原因。
//
// 安装器的完整输出可能有几十 KB 且混着下载日志，不能直接展示；但它对失败
// 原因的描述往往很具体（缺少 launcher_profiles.json、代理不可用、Java 版本
// 不匹配），只回一句「执行失败」会让用户无从下手。
//
// 只提取第一条匹配到的已知原因；都匹配不到时退回通用文案。
func installerFailureMessage(output string) string {
	lower := strings.ToLower(output)
	cases := []struct {
		marker  string
		message string
	}{
		{"there is no minecraft launcher profile", "官方安装器未找到 launcher_profiles.json，请重试安装。"},
		{"connection reset", "官方安装器下载依赖时连接被重置，请检查网络或代理设置后重试。"},
		{"connection timed out", "官方安装器下载依赖超时，请检查网络或代理设置后重试。"},
		{"unknownhostexception", "官方安装器无法解析下载地址的域名，请检查网络或 DNS 设置。"},
		{"access denied", "官方安装器没有写入权限，请检查数据目录权限。"},
		{"unsupportedclassversionerror", "当前 Java 版本过低，无法运行该加载器安装器，请改用更高版本的 Java。"},
		{"could not find or load main class", "官方安装器文件可能已损坏，请重新下载后重试。"},
	}
	for _, item := range cases {
		if strings.Contains(lower, item.marker) {
			return item.message
		}
	}
	return "官方安装器执行失败，请确认 Java 版本与磁盘权限后重试。"
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

// String 返回已捕获输出的文本。
func (b *limitedBuffer) String() string { return b.buffer.String() }

func (b *limitedBuffer) Write(data []byte) (int, error) {
	original := len(data)
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.buffer.Write(data)
	}
	return original, nil
}

func safeVersionID(versionID string) bool {
	if versionID == "" || versionID == "." || versionID == ".." || len(versionID) > 128 {
		return false
	}
	normalized, err := artifact.ValidateRelativePath(versionID)
	return err == nil && normalized == versionID && !strings.ContainsAny(versionID, `/\\:`)
}
