package launch

import "strings"

const (
	// ModLauncherCompatVersion 是修复 Java 8u321+ 兼容问题的 ModLauncher 版本。
	//
	// Forge 36.2.26+ 通过升级到该版本修复了
	// ManifestEntryVerifier(Manifest) 构造器被 JDK 移除导致的
	// NoSuchMethodError；8.1.3 在类加载时会按 JDK 实际构造器做反射适配。
	ModLauncherCompatVersion = "8.1.3"

	// ModLauncherCompatRelativePath 是 ModLauncher 兼容 jar 在核心根下的相对路径。
	ModLauncherCompatRelativePath = "libraries/cpw/mods/modlauncher/8.1.3/modlauncher-8.1.3.jar"

	// ModLauncherCompatURL 是官方 Forge Maven 上的 ModLauncher 8.1.3 下载地址。
	ModLauncherCompatURL = "https://maven.minecraftforge.net/cpw/mods/modlauncher/8.1.3/modlauncher-8.1.3.jar"

	// ModLauncherCompatSHA1 是 ModLauncher 8.1.3 的官方 SHA-1。
	ModLauncherCompatSHA1 = "6d0bfd78e025a87d43985e30907aa9ecbc51b2d6"

	// ModLauncherCompatSize 是 ModLauncher 8.1.3 的字节数。
	ModLauncherCompatSize int64 = 126747
)

// ForgeNeedsModLauncherCompatibility 判断 Forge 版本是否落在旧 ModLauncher
// 与 Java 8u321+ 不兼容的范围内。
//
// 范围取自 HMCL/PCL 的已知兼容表：1.16.3 从 Forge 34.1.27 起，1.16.4 全部，
// 1.16.5 在 Forge 36.2.25 及之前（36.2.26 起 Forge 上游升级 ModLauncher 修复）。
func ForgeNeedsModLauncherCompatibility(mcVersion, forgeVersion string) bool {
	mc := strings.TrimSpace(mcVersion)
	forge := strings.TrimSpace(forgeVersion)
	if forge == "" {
		return false
	}
	switch mc {
	case "1.16.3":
		return compareVersionNumbers(forge, "34.1.27") >= 0
	case "1.16.4":
		return true
	case "1.16.5":
		return compareVersionNumbers(forge, "36.2.25") <= 0
	default:
		return false
	}
}

// needsModLauncher813 判断给定版本是否应把旧的 ModLauncher 8.x 替换为 8.1.3。
func needsModLauncher813(merged *mergedVersion) bool {
	if merged == nil {
		return false
	}
	mcVersion, forgeVersion, ok := forgeVersionFromVersionID(merged.ID)
	if !ok || !ForgeNeedsModLauncherCompatibility(mcVersion, forgeVersion) {
		return false
	}
	for _, library := range merged.Libraries {
		version, isModLauncher := modLauncherLibraryVersion(library.Name)
		if isModLauncher && modLauncherNeedsUpgrade(version) {
			return true
		}
	}
	return false
}

// modLauncherOverrideRelativePath 返回需要替换的 ModLauncher 兼容 jar 路径。
//
// 只对实际声明了旧 ModLauncher 8.x 的库条目返回；其它库和已不是旧版本的
// 库保持原路径。
func modLauncherOverrideRelativePath(merged *mergedVersion, library libraryJSON) string {
	if !needsModLauncher813(merged) {
		return ""
	}
	version, ok := modLauncherLibraryVersion(library.Name)
	if !ok || !modLauncherNeedsUpgrade(version) {
		return ""
	}
	return ModLauncherCompatRelativePath
}

// ModLauncherCompatibilityNeeded 读取版本元数据并判断是否需要 ModLauncher 8.1.3
// 兼容替换。instance 启动前准备用它决定是否下载兼容 jar。
func ModLauncherCompatibilityNeeded(root, versionID string) bool {
	mcVersion, _, ok := forgeVersionFromVersionID(versionID)
	if !ok || (mcVersion != "1.16.3" && mcVersion != "1.16.4" && mcVersion != "1.16.5") {
		return false
	}
	outcome := loadMergedVersion(root, versionID)
	return needsModLauncher813(outcome.merged)
}

// forgeVersionFromVersionID 从 `1.16.4-forge-35.1.37` 这类版本 id 中解析出
// Minecraft 与 Forge 版本。
func forgeVersionFromVersionID(versionID string) (string, string, bool) {
	lower := strings.ToLower(strings.TrimSpace(versionID))
	const marker = "-forge-"
	index := strings.Index(lower, marker)
	if index <= 0 || index+len(marker) >= len(lower) {
		return "", "", false
	}
	return lower[:index], lower[index+len(marker):], true
}

// modLauncherLibraryVersion 解析 `cpw.mods:modlauncher:<version>` 坐标。
func modLauncherLibraryVersion(name string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(name), ":")
	if len(parts) != 3 || parts[0] != "cpw.mods" || parts[1] != "modlauncher" {
		return "", false
	}
	version := strings.TrimSpace(parts[2])
	if version == "" {
		return "", false
	}
	return version, true
}

// modLauncherNeedsUpgrade 只替换 ModLauncher 8.x 中早于 8.1.3 的版本。
func modLauncherNeedsUpgrade(version string) bool {
	numbers := parseVersionNumbers(version)
	if len(numbers) == 0 || numbers[0] != 8 {
		return false
	}
	return compareVersionNumbers(version, ModLauncherCompatVersion) < 0
}

func parseVersionNumbers(value string) []int {
	fields := strings.Split(strings.TrimSpace(value), ".")
	numbers := make([]int, 0, len(fields))
	for _, field := range fields {
		number := 0
		for _, r := range field {
			if r < '0' || r > '9' {
				break
			}
			number = number*10 + int(r-'0')
		}
		numbers = append(numbers, number)
	}
	return numbers
}

func compareVersionNumbers(left, right string) int {
	a := parseVersionNumbers(left)
	b := parseVersionNumbers(right)
	for index := 0; index < len(a) || index < len(b); index++ {
		av, bv := 0, 0
		if index < len(a) {
			av = a[index]
		}
		if index < len(b) {
			bv = b[index]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}
