package launch

import (
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/lwjgl2arm64"
)

// applyLWJGL2Arm64LibraryOverride 与 version 包共用同一替换规则，在合并后的
// launch 库视图上替换旧版 LWJGL2/JInput 坐标，使 classpath、库存在性检查与
// natives 需求检查自动指向替换后的主 jar（且不把纯 natives 条目放进 classpath）。
func applyLWJGL2Arm64LibraryOverride(libraries []libraryJSON) []libraryJSON {
	names := make([]string, 0, len(libraries))
	for _, library := range libraries {
		names = append(names, library.Name)
	}
	if !lwjgl2arm64.HasLegacyLWJGL2(names) {
		return libraries
	}

	specs := lwjgl2arm64.Specs()
	replacements := make([]libraryJSON, 0, len(specs))
	for _, spec := range specs {
		entry := libraryJSON{Name: spec.Coordinate}
		if spec.Artifact != nil {
			entry.Downloads = &libraryDownloadsJSON{
				Artifact: &downloadArtifactJSON{Path: spec.Artifact.Path, Size: spec.Artifact.Size},
			}
		} else if spec.NativeDownload != nil {
			entry.Downloads = &libraryDownloadsJSON{
				Classifiers: map[string]*downloadArtifactJSON{
					spec.ClassifierKey: {Path: spec.NativeDownload.Path, Size: spec.NativeDownload.Size},
				},
			}
			entry.Natives = map[string]string{"osx": spec.ClassifierKey}
		}
		replacements = append(replacements, entry)
	}

	result := make([]libraryJSON, 0, len(libraries)+len(replacements))
	inserted := false
	for _, library := range libraries {
		if lwjgl2arm64.IsReplacedGroupArtifact(library.Name) {
			if !inserted {
				result = append(result, replacements...)
				inserted = true
			}
			continue
		}
		result = append(result, library)
	}
	if !inserted {
		result = append(result, replacements...)
	}
	return result
}

// isLWJGL2Arm64OverlayMainJar 判断库条目是否为本叠加层注入的 3 个替换主 jar。
func isLWJGL2Arm64OverlayMainJar(library libraryJSON) bool {
	for _, spec := range lwjgl2arm64.Specs() {
		if spec.Artifact != nil && library.Name == spec.Coordinate {
			return true
		}
	}
	return false
}

// legacyLWJGL2Arm64DYLDEnv 为使用 arm64 Legacy Fabric LWJGL2 的游戏进程补充
// `DYLD_LIBRARY_PATH`，解析替换后的 `liblwjgl.jnilib` 间接依赖 `@rpath/libjawt.dylib`。
//
// 实测结论（Zulu 8 arm64 + macOS arm64）：
//   - `liblwjgl.jnilib`（由 `liblwjgl-macos-aarch64.dylib` 映射而来）链接 `@rpath/libjawt.dylib`；
//   - Java 可执行文件的 LC_RPATH 只有 `@loader_path/.`（jre/bin），不包含 libjawt 所在目录；
//   - 直接 System.load libjawt 或设置只含 jre/lib 的 DYLD_LIBRARY_PATH 都不行（后者会让 JVM
//     自身的 libjpeg 找不到 jre/lib/server/libjvm.dylib）；
//   - 把 `<javaHome>/jre/lib`（含 libjawt）与 `<javaHome>/jre/lib/server`（含 libjvm）同时
//     放进 DYLD_LIBRARY_PATH 后，窗口、OpenAL、JInput 均实测加载成功。
//
// 只针对 natives 目录里带有 arm64 标记文件 `liblwjgl-macos-aarch64.dylib` 的旧版 LWJGL2 实例生效，
// 不影响现代 LWJGL3 实例或其他平台。
func legacyLWJGL2Arm64DYLDEnv(env []string, javaPath, nativesDir string) []string {
	// 与 prepareLWJGL2Arm64Overlay 的启用门控保持一致，统一走 lwjgl2arm64.Enabled()
	// 的可注入宿主平台判断，测试注入 darwin 时本分支也能在非 macOS 平台被真实执行。
	if !lwjgl2arm64.Enabled() || strings.TrimSpace(javaPath) == "" || strings.TrimSpace(nativesDir) == "" {
		return env
	}
	marker := filepath.Join(nativesDir, lwjgl2arm64.LegacyLWJGLNativesDirMarker)
	if info, err := os.Stat(marker); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return env
	}

	resolvedJava := javaPath
	if evaluated, err := filepath.EvalSymlinks(javaPath); err == nil {
		resolvedJava = evaluated
	}
	homeDir := filepath.Dir(filepath.Dir(resolvedJava))
	candidates := []string{
		filepath.Join(homeDir, "jre", "lib", "server"),
		filepath.Join(homeDir, "jre", "lib"),
		filepath.Join(homeDir, "lib", "server"),
		filepath.Join(homeDir, "lib"),
	}
	parts := make([]string, 0, len(candidates)+2)
	seen := make(map[string]struct{}, len(candidates)+1)
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err != nil || !info.IsDir() {
			continue
		}
		if _, exists := seen[candidate]; exists {
			continue
		}
		seen[candidate] = struct{}{}
		parts = append(parts, candidate)
	}
	if len(parts) == 0 {
		return env
	}
	if _, exists := seen[nativesDir]; !exists {
		parts = append(parts, nativesDir)
	}

	filtered := make([]string, 0, len(env)+1)
	for _, item := range env {
		if strings.HasPrefix(item, "DYLD_LIBRARY_PATH=") {
			oldValue := strings.TrimPrefix(item, "DYLD_LIBRARY_PATH=")
			if oldValue != "" {
				parts = append(parts, oldValue)
			}
			continue
		}
		filtered = append(filtered, item)
	}
	return append(filtered, "DYLD_LIBRARY_PATH="+strings.Join(parts, string(os.PathListSeparator)))
}
