// Package lwjgl2arm64 集中定义旧版 LWJGL 2（Minecraft 1.0–1.12.2）在 macOS Apple Silicon
// （darwin/arm64）上的原生兼容替换方案。
//
// 背景：Mojang 官方为旧版 LWJGL 2.9.x 与 JInput 2.0.5 发布的 `natives-osx` 只包含
// i386 / x86_64（甚至 ppc）Mach-O 二进制，没有 arm64 切片；而 arm64 JVM 的 `dlopen`
// 会拒绝加载 x86_64 dylib（UnsatisfiedLinkError: fat file, but missing compatible architecture）。
//
// 本包只声明数据与纯函数，供 internal/launch（运行时叠加层注入、库路径与进程环境变量）共用，
// 不反向依赖任何业务包。实例 core 与官方清单从不因本包而修改。
package lwjgl2arm64

import (
	"runtime"
	"strings"
)

const (
	// Arm64LWJGLNativeArchiveEntry 是 Legacy Fabric LWJGL2 natives-osx 包内 arm64 LWJGL 文件名。
	Arm64LWJGLNativeArchiveEntry = "liblwjgl-macos-aarch64.dylib"

	// StandardLWJGLNativesFileName 是 LWJGL 2 `Sys.loadLibrary("lwjgl")` 最终回退查找的标准文件名。
	// 实测（Zulu 8 arm64）：Sys 的 `mapLibraryName` 首查 `liblwjgl-<os>-<arch>.jnilib`（不是 .dylib），
	// 找不到时回退 `System.loadLibrary("lwjgl")`，即在 java.library.path 中查找 `liblwjgl.jnilib`。
	// 因此解压后必须把 Arm64LWJGLNativeArchiveEntry 同步写入该标准文件名。
	StandardLWJGLNativesFileName = "liblwjgl.jnilib"

	// StandardJInputNativesFileName 是 JInput 在 macOS 加载的 `libjinput-osx` 文件名。
	StandardJInputNativesFileName = "libjinput-osx.jnilib"

	// LegacyLWJGLNativesDirMarker 用于进程环境变量判断 natives 目录是否已完成 arm64 替换。
	LegacyLWJGLNativesDirMarker = Arm64LWJGLNativeArchiveEntry
)

// Download 描述一个可直接下载并校验的 Maven 制品。
type Download struct {
	// Path 为相对 libraries/ 的 Maven 布局路径。
	Path string
	// URL 为完整下载地址（直连 200，不依赖重定向白名单）。
	URL string
	// SHA1 为制品内容的十六进制 SHA-1。
	SHA1 string
	// Size 为制品字节数。
	Size int64
}

// Spec 描述一条替换后的库声明。
type Spec struct {
	// Coordinate 为 Maven 坐标 group:artifact:version。
	Coordinate string
	// Artifact 为主 JAR 下载描述；nil 表示纯 natives 条目（不进 classpath）。
	Artifact *Download
	// ClassifierKey 为非空时表示该条目声明 natives（osx → ClassifierKey）。
	ClassifierKey string
	// NativeDownload 为 natives 压缩包下载描述（ClassifierKey 非空时必填）。
	NativeDownload *Download
	// ExtractExclude 为解压排除规则（通常为 META-INF/）。
	ExtractExclude []string
}

// legacyFabricRepo 为 Legacy Fabric LWJGL2 fork 的 Maven 仓库根路径（直连 200）。
// 版本 2.9.4+legacyfabric.18 专为 MC 1.7.10 等旧版构建，内置 macOS 主线程派发修复与
// OpenAL Soft（arm64 原生），且 `lwjgl` Java 库本身无独立原生依赖。
const legacyFabricRepo = "https://repo.legacyfabric.net/legacyfabric/org/lwjgl/lwjgl"

// jinputMavenCentral 为 Maven Central 的 `net.java.jinput` 仓库根。
const jinputMavenCentral = "https://repo.maven.apache.org/maven2/net/java/jinput"

// replacementSpecs 为替换后的 5 条库声明（3 个主 jar + 2 个原生压缩包）。
//
// 为什么 JInput 主 jar 用 2.0.9、natives 用 2.0.10：
//   - `net.java.jinput:jinput:2.0.10` 的 class 字节码是 Java 17（major 61），在 MC 1.7.10
//     所需的 Java 8 上会抛 UnsupportedClassVersionError；
//   - `jinput:2.0.9` 是 Java 8 字节码（major 52）的 uber jar（已内嵌 jutils）；
//   - `jinput:2.0.10` 的 `natives-all` 里 `libjinput-osx.jnilib` 是 [x86_64, arm64] 通用二进制，
//     且与 2.0.9 的 JNI 导出符号集合完全一致（已用 nm 逐一比对）。
func replacementSpecs() []Spec {
	return []Spec{
		{
			Coordinate: "org.lwjgl.lwjgl:lwjgl:2.9.4+legacyfabric.18",
			Artifact: &Download{
				Path: "org/lwjgl/lwjgl/lwjgl/2.9.4+legacyfabric.18/lwjgl-2.9.4+legacyfabric.18.jar",
				URL:  legacyFabricRepo + "/lwjgl/2.9.4+legacyfabric.18/lwjgl-2.9.4+legacyfabric.18.jar",
				SHA1: "79f6fff1b28e0299326dc310b994a5e93779b38e",
				Size: 1081488,
			},
		},
		{
			Coordinate: "org.lwjgl.lwjgl:lwjgl_util:2.9.4+legacyfabric.18",
			Artifact: &Download{
				Path: "org/lwjgl/lwjgl/lwjgl_util/2.9.4+legacyfabric.18/lwjgl_util-2.9.4+legacyfabric.18.jar",
				URL:  legacyFabricRepo + "/lwjgl_util/2.9.4+legacyfabric.18/lwjgl_util-2.9.4+legacyfabric.18.jar",
				SHA1: "867f59f4e94163e420fac1336799cf137ea8e9c0",
				Size: 180575,
			},
		},
		{
			Coordinate:    "org.lwjgl.lwjgl:lwjgl-platform:2.9.4+legacyfabric.18",
			ClassifierKey: "natives-osx",
			NativeDownload: &Download{
				Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.4+legacyfabric.18/lwjgl-platform-2.9.4+legacyfabric.18-natives-osx.jar",
				URL:  legacyFabricRepo + "/lwjgl-platform/2.9.4+legacyfabric.18/lwjgl-platform-2.9.4+legacyfabric.18-natives-osx.jar",
				SHA1: "c033470fce6c1faf2fae0b44415c503bf6a54eaf",
				Size: 1600188,
			},
			ExtractExclude: []string{"META-INF/"},
		},
		{
			Coordinate: "net.java.jinput:jinput:2.0.9",
			Artifact: &Download{
				Path: "net/java/jinput/jinput/2.0.9/jinput-2.0.9.jar",
				URL:  jinputMavenCentral + "/jinput/2.0.9/jinput-2.0.9.jar",
				SHA1: "5c05470d6ede64e77b1f24a052ea2650aecf4036",
				Size: 207250,
			},
		},
		{
			Coordinate:    "net.java.jinput:jinput-platform:2.0.10",
			ClassifierKey: "natives-all",
			NativeDownload: &Download{
				// Path 显式指向真实制品路径；Coordinate 中的版本号只作库条目身份标识，
				// mavenPlanArtifact / RuntimeLibraryPaths 均优先使用 entry.Path。
				Path: "net/java/jinput/jinput/2.0.10/jinput-2.0.10-natives-all.jar",
				URL:  jinputMavenCentral + "/jinput/2.0.10/jinput-2.0.10-natives-all.jar",
				SHA1: "d3c92af9ffdc5923bef52e3dfd4ea10148290a1b",
				Size: 255841,
			},
			ExtractExclude: []string{"META-INF/"},
		},
	}
}

// Specs 返回替换声明的深拷贝列表，避免调用方修改包内模板。
func Specs() []Spec {
	base := replacementSpecs()
	out := make([]Spec, len(base))
	for index, spec := range base {
		cloned := spec
		if spec.Artifact != nil {
			artifactCopy := *spec.Artifact
			cloned.Artifact = &artifactCopy
		}
		if spec.NativeDownload != nil {
			nativeCopy := *spec.NativeDownload
			cloned.NativeDownload = &nativeCopy
		}
		cloned.ExtractExclude = append([]string(nil), spec.ExtractExclude...)
		out[index] = cloned
	}
	return out
}

// hostGOOS 用于测试注入平台；生产值来自 Go 编译期常量。
// 注意：不检查启动器自身的 GOARCH，架构门控由目标 Java 可执行文件的 Mach-O 切片决定。
var hostGOOS = runtime.GOOS

// Enabled 判断当前运行平台是否支持本方案（仅 macOS，因为产物均为 darwin dylib/jnilib）。
func Enabled() bool {
	return hostGOOS == "darwin"
}

// SetHostGOOSForTest 仅供测试注入宿主平台标识，返回恢复原值的函数。
// 本包测试可直接读写 hostGOOS；跨包测试（如 internal/launch 的叠加层用例）
// 必须经由本入口注入，使 darwin-only 的门控逻辑在任意平台的 CI 上都能被真实执行，
// 而不是因 Enabled() 恒为 false 而空转通过。生产代码不得调用。
func SetHostGOOSForTest(goos string) (restore func()) {
	orig := hostGOOS
	hostGOOS = goos
	return func() { hostGOOS = orig }
}

func groupArtifact(coordinate string) string {
	parts := strings.Split(coordinate, ":")
	if len(parts) < 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return ""
	}
	return parts[0] + ":" + parts[1]
}

// IsReplacedGroupArtifact 判断坐标的 group:artifact 是否属于本次整体替换的五件套。
// 不限制版本号：旧版整合包可能把 lwjgl 声明为 2.9.0 / 2.9.3 等变体，替换时需全部清掉，
// 避免旧主 jar 留在 classpath 或旧原生包后解压覆盖新二进制。
func IsReplacedGroupArtifact(coordinate string) bool {
	switch groupArtifact(coordinate) {
	case "org.lwjgl.lwjgl:lwjgl",
		"org.lwjgl.lwjgl:lwjgl_util",
		"org.lwjgl.lwjgl:lwjgl-platform",
		"net.java.jinput:jinput",
		"net.java.jinput:jinput-platform":
		return true
	default:
		return false
	}
}

// IsReplacementCoordinate 判断坐标是否恰为替换模板中的某一条（版本号精确匹配）。
func IsReplacementCoordinate(coordinate string) bool {
	for _, spec := range replacementSpecs() {
		if spec.Coordinate == coordinate {
			return true
		}
	}
	return false
}

// IsLegacyLWJGL2MainLibrary 判断坐标是否为旧版 LWJGL2 主库（版本号以 `2.` 开头），
// 用于避免误改已经使用 LWJGL3 的现代版本。
func IsLegacyLWJGL2MainLibrary(coordinate string) bool {
	parts := strings.Split(coordinate, ":")
	return len(parts) >= 3 && parts[0] == "org.lwjgl.lwjgl" && parts[1] == "lwjgl" && strings.HasPrefix(parts[2], "2.")
}

// HasLegacyLWJGL2 判断给定坐标列表是否包含旧版 LWJGL2 主库（纯函数，不限平台）。
func HasLegacyLWJGL2(coordinates []string) bool {
	for _, coordinate := range coordinates {
		if IsLegacyLWJGL2MainLibrary(coordinate) {
			return true
		}
	}
	return false
}

// NeedsOverrideForCoordinates 判断给定合并库坐标列表是否可在当前平台应用本替换方案。
func NeedsOverrideForCoordinates(coordinates []string) bool {
	return Enabled() && HasLegacyLWJGL2(coordinates)
}
