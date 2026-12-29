package launch

import (
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// loaderRuntimeClasspath 描述加载器在普通版本声明之外补充的运行期 classpath 条目。
//
// Forge 26.1+ 把打过补丁的客户端放在普通 libraries 中（forge:<ver>:client），
// 它必须先于原版客户端。使用 BootstrapLauncher 的 NeoForge 版本（21.1–21.8）
// 把补丁客户端和 universal 只放在 install_profile 中：补丁客户端排在原版
// 之后，让 FML 的 GameLocator 识别到原版与补丁客户端并屏蔽未打补丁的原版类；
// universal 本体补在普通库之后。该顺序由真实 NeoForge 26.4.1 启动验证，不能
// 简单套用 Forge 的前置顺序。
//
// FML 10 的 net.neoforged.fml.startup.Client（NeoForge 21.9+）是例外：它必须
// 保持 production classpath，由 FML 从 libraryDirectory 自行加载补丁客户端与
// universal，不能在这里追加任何含 Minecraft/NeoForge 类的 jar。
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
	// NeoForge 21.9+ 的 FML 10 启动器在 production 模式下由 GameLocator
	// 从 libraryDirectory 自行定位 minecraft-client-patched（或组合
	// srg/extra/neoforge-client）与 universal。把它们放进 JVM classpath
	// 会让 FMLLoader 看到 Minecraft/NeoForge 类而误判为 DEV，继而要求
	// 不适用于这些产物的 Minecraft-Dists 清单属性。因此这里保持原版
	// 客户端 + 普通库的 classpath，不补充任何加载器私有制品。
	if strings.TrimSpace(merged.MainClass) == "net.neoforged.fml.startup.Client" {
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
		// 使用 BootstrapLauncher 的 NeoForge 版本（21.1–21.8）直接产出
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
