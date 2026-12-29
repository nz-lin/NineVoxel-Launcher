package launch

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// loaderRuntimeClasspath 描述加载器在普通版本声明之外补充的运行期 classpath 条目。
//
// Forge 26.1+ 把打过补丁的客户端放在普通 libraries 中（forge:<ver>:client），
// 它必须先于原版客户端。NeoForge 的补丁客户端和 universal 都只在
// install_profile 中声明：补丁客户端排在原版之后，让 FML 的 GameLocator
// 识别到原版与补丁客户端并屏蔽未打补丁的原版类；universal 本体补在普通库
// 之后。该顺序由真实 NeoForge 26.4.1 启动验证，不能简单套用 Forge 的前置顺序。
type loaderRuntimeClasspath struct {
	// PatchedClient 是打过补丁的客户端 jar 的绝对路径；不存在时为空。
	PatchedClient string
	// PatchedAfterVanilla 表示补丁客户端排在原版之后（NeoForge）。
	PatchedAfterVanilla bool
	// ExtraLibraries 是未在继承链版本 JSON 中声明、但运行期必须存在的库绝对路径。
	ExtraLibraries []string
}

// resolveLoaderRuntimeClasspath 识别需要特殊排序或补充的加载器运行期条目。
//
// 只读取文件元数据，不创建、不解压、不改写版本 JSON。普通 Fabric/Quilt/原版返回零值，
// 从而保持原有 classpath 顺序不变。
func resolveLoaderRuntimeClasspath(root string, merged *mergedVersion) loaderRuntimeClasspath {
	runtime := loaderRuntimeClasspath{}
	if merged == nil {
		return runtime
	}
	seen := make(map[string]struct{}, len(merged.Libraries))
	for _, library := range merged.Libraries {
		relative := libraryRelativePath(library)
		if relative == "" {
			continue
		}
		absolute, err := resolveInside(root, relative)
		if err != nil {
			continue
		}
		seen[absolute] = struct{}{}
		if isForgePatchedClientLibrary(library.Name) && isRegularNonEmptyFile(absolute) {
			runtime.PatchedClient = absolute
		}
	}

	// 当前 NeoForge 版本目录形如 neoforge-<loaderVersion>。旧式 NeoForge 使用
	// Forge 目录名且布局不同，不能只凭名字套用新约定，因此这里限定前缀。
	loaderVersion, ok := strings.CutPrefix(merged.ID, "neoforge-")
	if !ok || loaderVersion == "" {
		return runtime
	}
	patchedRelative, pathErr := artifact.LibraryRelPath(
		"net/neoforged/minecraft-client-patched/" + loaderVersion + "/minecraft-client-patched-" + loaderVersion + ".jar",
	)
	if pathErr != nil {
		return runtime
	}
	universalRelative, pathErr := artifact.LibraryRelPath(
		"net/neoforged/neoforge/" + loaderVersion + "/neoforge-" + loaderVersion + "-universal.jar",
	)
	if pathErr != nil {
		return runtime
	}
	if patched, err := resolveInside(root, patchedRelative); err == nil && isRegularNonEmptyFile(patched) {
		runtime.PatchedClient = patched
		runtime.PatchedAfterVanilla = true
	} else {
		// 部分 NeoForge 版本（例如 21.9.x beta）的安装器直接产出
		// `neoforge-<version>-client.jar` 作为打过补丁的客户端，而不是
		// NeoForm 重新命名的 minecraft-client-patched jar。两者语义相同，
		// 都必须排在原版客户端之后交给 FML。
		legacyPatchedRelative, legacyErr := artifact.LibraryRelPath(
			"net/neoforged/neoforge/" + loaderVersion + "/neoforge-" + loaderVersion + "-client.jar",
		)
		if legacyErr == nil {
			if legacyPatched, resolveErr := resolveInside(root, legacyPatchedRelative); resolveErr == nil &&
				isRegularNonEmptyFile(legacyPatched) {
				runtime.PatchedClient = legacyPatched
				runtime.PatchedAfterVanilla = true
				// NeoForge 21.9.x 的旧安装管线把可执行 Minecraft 类与资源
				// 分开产出：neoforge-<ver>-client.jar 只有类，资源与
				// assets/.mcassetsroot、data/.mcassetsroot 在并排的
				// client-<neoform>-extra.jar。FML 10 的 RequiredSystemFiles
				// 会在 classpath 上查找这两个标记，缺了就会报
				// "The patched Minecraft jar is missing"。
				// 21.10 起 patched jar 已合并资源，不会进入这里。
				if loaderVersionAtLeast(loaderVersion, "21.9") {
					if resourceJar := findNeoForgeClientResourceJar(root, merged); resourceJar != "" {
						if _, exists := seen[resourceJar]; !exists {
							runtime.ExtraLibraries = append(runtime.ExtraLibraries, resourceJar)
						}
					}
				}
			}
		}
	}
	if universal, err := resolveInside(root, universalRelative); err == nil && isRegularNonEmptyFile(universal) {
		if _, exists := seen[universal]; !exists {
			runtime.ExtraLibraries = append(runtime.ExtraLibraries, universal)
		}
	}
	return runtime
}

// loaderVersionAtLeast 比较以点分隔的加载器版本号开头数字段（忽略 -beta 等后缀）。
func loaderVersionAtLeast(value, minimum string) bool {
	parse := func(text string) []int {
		fields := strings.Split(strings.TrimSpace(text), ".")
		result := make([]int, 0, len(fields))
		for _, field := range fields {
			number := 0
			for _, r := range field {
				if r < '0' || r > '9' {
					break
				}
				number = number*10 + int(r-'0')
			}
			result = append(result, number)
		}
		return result
	}
	actual := parse(value)
	required := parse(minimum)
	for index := 0; index < len(actual) || index < len(required); index++ {
		a, b := 0, 0
		if index < len(actual) {
			a = actual[index]
		}
		if index < len(required) {
			b = required[index]
		}
		if a != b {
			return a > b
		}
	}
	return true
}

// findNeoForgeClientResourceJar 在实例核心中定位当前 Minecraft 版本对应的
// client-<neoform>-extra.jar（NeoForge 21.9 旧安装管线的资源 jar）。
//
// 目录名由 NeoForm 版本构成，如 1.21.9-20250930.151910；用继承链末尾的
// 原版版本号做前缀匹配，避免混入同一实例核心中其它版本的残留产物。
func findNeoForgeClientResourceJar(root string, merged *mergedVersion) string {
	if merged == nil || len(merged.InheritChain) == 0 {
		return ""
	}
	baseVersion := strings.TrimSpace(merged.InheritChain[len(merged.InheritChain)-1])
	if baseVersion == "" {
		return ""
	}
	clientDirectory, err := resolveInside(root, filepath.Join("libraries", "net", "minecraft", "client"))
	if err != nil {
		return ""
	}
	entries, readErr := os.ReadDir(clientDirectory)
	if readErr != nil {
		return ""
	}
	directories := make([]string, 0, 2)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == baseVersion || strings.HasPrefix(name, baseVersion+"-") {
			directories = append(directories, name)
		}
	}
	sort.Strings(directories)
	for index := len(directories) - 1; index >= 0; index-- {
		matches, _ := filepath.Glob(filepath.Join(clientDirectory, directories[index], "client-*-extra.jar"))
		sort.Strings(matches)
		for candidate := len(matches) - 1; candidate >= 0; candidate-- {
			if isRegularNonEmptyFile(matches[candidate]) {
				return matches[candidate]
			}
		}
	}
	return ""
}

// isForgePatchedClientLibrary 判断一条库坐标是否为 Forge 的补丁客户端。
//
// 例：net.minecraftforge:forge:26.1-62.0.9:client。NeoForge 的
// minecraft-client-patched 不在这里识别，它不在版本 JSON 的 libraries 中。
func isForgePatchedClientLibrary(name string) bool {
	parts := strings.Split(strings.TrimSpace(name), ":")
	return len(parts) == 4 &&
		parts[0] == "net.minecraftforge" &&
		parts[1] == "forge" &&
		parts[2] != "" &&
		parts[3] == "client"
}
