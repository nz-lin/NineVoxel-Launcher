package launch

import (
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
	}
	if universal, err := resolveInside(root, universalRelative); err == nil && isRegularNonEmptyFile(universal) {
		if _, exists := seen[universal]; !exists {
			runtime.ExtraLibraries = append(runtime.ExtraLibraries, universal)
		}
	}
	return runtime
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
