package launch

import (
	"path/filepath"
	"strings"
)

const (
	bootstrapLauncherMainClass    = "cpw.mods.bootstraplauncher.BootstrapLauncher"
	forgeBootstrapMainClass       = "net.minecraftforge.bootstrap.ForgeBootstrap"
	bootstrapLauncherModuleExport = "cpw.mods.bootstraplauncher/cpw.mods.bootstraplauncher=ALL-UNNAMED"
)

// applyLoaderCompatibilityArguments 补上加载器主类在自定义 Java 引导器下所需的
// JVM 兼容参数。
//
// 九宁通过内嵌 EntryPoint 以反射方式调用游戏主类，而 Forge 1.17+ 的
// BootstrapLauncher 位于具名模块中，不会向未命名模块导出自己的包；不补导出
// 时会在真正启动游戏前抛 InaccessibleObjectException。参考实现直接把真实主类
// 交给 JVM 或在启动参数中声明模块访问权限。这里只对需要的主类补最少参数，
// 其他版本保持原参数不变。
func applyLoaderCompatibilityArguments(plan *LaunchPlan, coreRoot string, javaMajor int) {
	if plan == nil {
		return
	}
	mainClass := strings.TrimSpace(plan.MainClass)
	if mainClass == bootstrapLauncherMainClass && javaMajor >= 9 &&
		!hasJvmArgumentValue(plan.JVMMajorArgs, bootstrapLauncherModuleExport) {
		plan.JVMMajorArgs = append([]ArgumentPart{
			{Value: "--add-exports", Source: argumentSourceLauncher},
			{Value: bootstrapLauncherModuleExport, Source: argumentSourceLauncher},
		}, plan.JVMMajorArgs...)
	}
	if mainClass == forgeBootstrapMainClass {
		libraryDirectory := filepath.Join(coreRoot, "libraries")
		if !hasJvmArgumentPrefix(plan.JVMMajorArgs, "-DlibraryDirectory=") {
			plan.JVMMajorArgs = append([]ArgumentPart{
				{Value: "-DlibraryDirectory=" + libraryDirectory, Source: argumentSourceLauncher},
			}, plan.JVMMajorArgs...)
		}
	}
}

func hasJvmArgumentValue(parts []ArgumentPart, value string) bool {
	for _, part := range parts {
		if strings.TrimSpace(part.Value) == value {
			return true
		}
	}
	return false
}

func hasJvmArgumentPrefix(parts []ArgumentPart, prefix string) bool {
	for _, part := range parts {
		if strings.HasPrefix(strings.TrimSpace(part.Value), prefix) {
			return true
		}
	}
	return false
}
