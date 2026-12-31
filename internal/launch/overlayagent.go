// 本文件实现「游戏内覆盖层（Java Agent）」的 Go 侧：内嵌 Agent Jar、落地、组装 JVM 参数。
//
// 实现路线（不是模组）：
//
//   - 启动游戏时追加 `-javaagent:<jar>`，JVM 在加载游戏主类之前执行 Agent 的 premain；
//
//   - Agent 用 ASM 在 LWJGL 的呈现方法入口插入钩子（LWJGL3/GLFW 的
//     `GLFW.glfwSwapBuffers(long)`、LWJGL3/SDL 的 `SDLVideo.SDL_GL_SwapWindow(long)`
//     ——Minecraft 26.3 起窗口与呈现改用 SDL3、LWJGL2 的 `Display.swapBuffers()`），
//     在游戏自己的 OpenGL 帧末绘制覆盖层 UI；
//
//   - 不依赖任何加载器，原版实例同样生效；不修改游戏 jar 或磁盘上的类文件；
//
//   - 是否注入由设置项 `launch.inGameOverlay`（默认开启）控制。
//
//   - Minecraft 26.4+ 默认走 RenderPearl（Vulkan/DXGI 呈现链），此时改为在
//     `GameRenderer.render()` 返回前插入钩子，通过 RenderPearl API 在帧末合成覆盖层；
//
//   - 钩子不触发时覆盖层静默不显示，不影响游戏启动。
package launch

import (
	"embed"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/settings"
)

// overlayAgentFS 内嵌覆盖层 Agent 的编译产物。
//
// 重新编译的命令见 overlayagent/README.md（scripts/build-overlay-agent.sh）。
// 产物已提交到仓库，构建启动器本体时不依赖本机 JDK 或网络。
//
//go:embed overlayagent/ninevoxel-overlay-agent.jar
var overlayAgentFS embed.FS

const (
	// overlayAgentEmbeddedPath 是内嵌路径（相对 internal/launch 包目录）。
	overlayAgentEmbeddedPath = "overlayagent/ninevoxel-overlay-agent.jar"

	// overlayAgentJarName 是落地后的文件名。
	overlayAgentJarName = "ninevoxel-overlay-agent.jar"

	// overlayAgentTempDirPattern 是落地目录名前缀。
	//
	// 与引导器一致，每次启动写一份独立目录：多实例并发启动时互不覆盖，
	// 也不会复用旧版本残留的 Jar。
	overlayAgentTempDirPattern = "ninevoxel-overlay-agent-"

	// overlayAgentFileMode / overlayAgentDirMode 是落地文件与目录权限。
	overlayAgentFileMode = 0o600
	overlayAgentDirMode  = 0o700

	// overlayAgentVersionArg 是传给 Agent 的版本号（显示在覆盖层面板里）。
	//
	// 与 `${launcher_version}` 同源，均取自 launcherVersion 常量。
	overlayAgentVersionArg = "-Dninevoxel.overlay.version=" + launcherVersion

	// overlaySettingsFileName 是覆盖层界面设置（HUD/透明度/缩放）在数据根下的持久化文件名。
	overlaySettingsFileName = "overlay-settings.properties"
)

// overlayConfigPathResolver 返回覆盖层设置文件的绝对路径（位于启动器数据根下）。
//
// 独立成变量便于测试替换数据根；解析失败时返回空串，此时不注入路径属性，
// 覆盖层会退回用户主目录下的默认位置，仍然可以持久化。
var overlayConfigPathResolver = func() string {
	root, rootErr := resolveResourceRoot()
	if rootErr != nil || strings.TrimSpace(root) == "" {
		return ""
	}
	return filepath.Join(root, overlaySettingsFileName)
}

// inGameOverlayEnabled 读取设置 `launch.inGameOverlay`，决定本次启动是否注入覆盖层。
//
// 设置服务不可用时按默认开启处理（fallback true），与设置项默认值一致。
func inGameOverlayEnabled() bool {
	return launchSettingBool(settings.KeyLaunchInGameOverlay, true)
}

// inGameOverlayHotkey 读取设置 `launch.inGameOverlayHotkey`。
//
// 非法或缺失时回退到默认 Shift+Tab，避免脏设置导致覆盖层打不开。
func inGameOverlayHotkey() string {
	hotkey := strings.TrimSpace(launchSettingString(settings.KeyLaunchInGameOverlayHotkey, settings.DefaultInGameOverlayHotkey))
	if !settings.IsValidOverlayHotkey(hotkey) {
		return settings.DefaultInGameOverlayHotkey
	}
	return hotkey
}

// prepareOverlayAgent 把内嵌的覆盖层 Agent Jar 写到临时目录，返回 Jar 绝对路径与清理函数。
//
// 每次启动落一份独立副本；随进程退出后的临时文件清理一并删除。
// 失败时返回 `LAUNCH_PROCESS_001`（与引导器落地失败同类）。
func prepareOverlayAgent() (string, func(), *Error) {
	tempDir, mkErr := os.MkdirTemp("", overlayAgentTempDirPattern)
	if mkErr != nil {
		return "", nil, newSystemError(ErrorCodeLaunchProcess, messageOverlayAgentUnavailable)
	}
	cleanup := func() {
		_ = os.RemoveAll(tempDir)
	}

	content, readErr := overlayAgentFS.ReadFile(overlayAgentEmbeddedPath)
	if readErr != nil {
		cleanup()
		return "", nil, newSystemError(ErrorCodeLaunchProcess, messageOverlayAgentUnavailable)
	}

	jarPath := filepath.Join(tempDir, overlayAgentJarName)
	if writeErr := os.WriteFile(jarPath, content, overlayAgentFileMode); writeErr != nil {
		cleanup()
		return "", nil, newSystemError(ErrorCodeLaunchProcess, messageOverlayAgentUnavailable)
	}
	return jarPath, cleanup, nil
}

// injectOverlayAgentArguments 把 `-javaagent:<jar>` 与覆盖层 JVM 属性插入 JVM 参数，
// 位置紧邻入口类之前（仍然满足「入口类是最后一个参数」的约束）。
//
// JVM 启动器允许选项与 `-cp` 交错出现，只要都在入口类之前；放在末尾
// 而不是开头，是为了不改变既有参数顺序测试与 argfile 组装顺序。
// jarPath 为空时原样返回（用于单元测试或不需要覆盖层的场景）。
// 属性值统一 URL 编码，避免实例名、账号名中的空格/中文破坏参数解析或日志脱敏。
func injectOverlayAgentArguments(args []string, jarPath string, plan *LaunchPlan) []string {
	if jarPath == "" || len(args) == 0 {
		return args
	}
	options := []string{"-javaagent:" + jarPath, overlayAgentVersionArg}
	options = append(options, "-Dninevoxel.overlay.hotkey="+url.QueryEscape(inGameOverlayHotkey()))
	if configPath := strings.TrimSpace(overlayConfigPathResolver()); configPath != "" {
		options = append(options, "-Dninevoxel.overlay.config="+url.QueryEscape(configPath))
	}
	if plan != nil {
		appendOverlayProperty := func(key, value string) {
			value = strings.TrimSpace(value)
			if value == "" {
				return
			}
			options = append(options, "-Dninevoxel.overlay."+key+"="+url.QueryEscape(value))
		}
		appendOverlayProperty("instanceId", plan.OverlayInstanceID)
		appendOverlayProperty("versionId", plan.OverlayVersionID)
		appendOverlayProperty("account", plan.OverlayAccountName)
		appendOverlayProperty("accountType", plan.OverlayAccountType)
		appendOverlayProperty("skinFace", plan.OverlaySkinFace)
		appendOverlayProperty("skinHat", plan.OverlaySkinHat)
	}
	mainClassIndex := len(args) - 1
	injected := make([]string, 0, len(args)+len(options))
	injected = append(injected, args[:mainClassIndex]...)
	injected = append(injected, options...)
	injected = append(injected, args[mainClassIndex])
	return injected
}
