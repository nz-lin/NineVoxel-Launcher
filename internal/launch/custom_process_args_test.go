package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/settings"
)

// captureFinalCommand 驱动完整链路 resolveStartLaunchRequest → buildPlanForLaunch
// → StartGameProcess，并捕获实际交给 exec.Command 的参数。
func captureFinalCommand(t *testing.T, config InstanceLaunchConfig) ([]string, string, *LaunchPlan) {
	t.Helper()
	root := t.TempDir()
	gameDir := filepath.Join(root, "instances", "inst-test", ".minecraft")
	coreDir := filepath.Join(root, "instances", "inst-test", "core")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeLaunchFixture(t, coreDir, "t", "client-jar")
	config.GameDirectory = gameDir
	config.CoreDirectory = coreDir
	config.MCVersion = "t"
	config.JavaMode = JavaFollowGlobal
	config.Installed = true
	testSvc.resolveInstanceLaunchConfig = func(string) (InstanceLaunchConfig, error) { return config, nil }

	var capturedName string
	var capturedArgs []string
	oldCommand := newOSCommand
	newOSCommand = func(name string, args ...string) *exec.Cmd {
		capturedName = name
		capturedArgs = append([]string{}, args...)
		// 真实可执行文件仅用于让 StartGameProcess 完成管道/脚本交接；参数来自被测链路。
		// ping.exe 只在 Windows 存在，非 Windows 用 sleep 保证占位进程真实可执行。
		if goruntime.GOOS == "windows" {
			return exec.Command("ping.exe", "-n", "5", "127.0.0.1")
		}
		return exec.Command("sleep", "5")
	}
	t.Cleanup(func() { newOSCommand = oldCommand })

	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"})
	if appErr != nil {
		t.Fatalf("解析启动请求失败: %s", appErr.Message)
	}
	plan, planErr := testSvc.buildPlanForLaunch(request)
	if planErr != nil {
		t.Fatalf("构建启动计划失败: %s", planErr.Message)
	}
	process, startErr := testSvc.StartGameProcess(plan, request.JavaPath)
	if startErr != nil {
		t.Fatalf("启动参数进程失败: %s", startErr.Message)
	}
	if process != nil && process.Process != nil {
		_ = process.Process.Kill()
		if process.Cmd != nil {
			_ = process.Cmd.Wait()
		}
	}
	return capturedArgs, capturedName, plan
}

func stubFinalCommandSettings(t *testing.T) {
	t.Helper()
	restore := replaceLaunchResolvers(t)
	t.Cleanup(restore)
	oldValidate := testSvc.validateJavaPathForLaunch
	testSvc.validateJavaPathForLaunch = func(string) JavaValidationResult {
		return JavaValidationResult{Valid: true, MajorVersion: 21}
	}
	t.Cleanup(func() { testSvc.validateJavaPathForLaunch = oldValidate })
	testSvc.resolveSelectedJavaRuntime = func() (string, error) { return "/fake/java", nil }
	testSvc.launchSettingString = func(key, fallback string) string {
		switch key {
		case settings.KeyLaunchJavaPath:
			return ""
		case settings.KeyLaunchJVMPreset:
			return "aikar"
		default:
			return fallback
		}
	}
	testSvc.launchSettingInt = func(key string, fallback int) int {
		switch key {
		case settings.KeyLaunchMaxMemoryMb:
			return 8192
		case settings.KeyLaunchResolutionWidth:
			return 1280
		case settings.KeyLaunchResolutionHeight:
			return 720
		case settings.KeyLaunchMinMemoryMb:
			return 0
		default:
			return fallback
		}
	}
	testSvc.launchSettingBool = func(key string, fallback bool) bool {
		if key == settings.KeyLaunchFullscreen {
			return true
		}
		return fallback
	}
}

// TestInstanceCustomMemoryAndJVMReachActualExecCommand 验证实例自定义内存/JVM
// 真正进入最终 exec.Command 参数：-Xmx4096M 与 -XX:+UseG1GC，同时不能用全局
// 8192 MB 或全局 Aikar 预设覆盖实例设置。
func TestInstanceCustomMemoryAndJVMReachActualExecCommand(t *testing.T) {
	stubFinalCommandSettings(t)
	args, name, plan := captureFinalCommand(t, InstanceLaunchConfig{
		MemoryMode: MemoryCustom, MemoryMB: 4096,
		JVMMode: JVMCustom, JVMArgs: "-XX:+UseG1GC",
	})
	if name != "/fake/java" {
		t.Fatalf("exec 可执行文件 = %q", name)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-Xmx4096M") {
		t.Fatalf("最终 exec 参数缺少 -Xmx4096M: %s", joined)
	}
	if !strings.Contains(joined, "-XX:+UseG1GC") {
		t.Fatalf("最终 exec 参数缺少实例自定义 JVM 参数 -XX:+UseG1GC: %s", joined)
	}
	if strings.Contains(joined, "-Xmx8192M") {
		t.Fatalf("实例自定义内存被全局 8192 MB 覆盖: %s", joined)
	}
	if strings.Contains(joined, "-XX:G1HeapRegionSize=8M") {
		t.Fatalf("实例自定义 JVM 模式不应叠加全局 Aikar 预设: %s", joined)
	}
	gameArgs := argumentValues(plan.GameArguments)
	for _, want := range []string{"--fullscreen", "--width", "1280", "--height", "720"} {
		if !containsString(gameArgs, want) {
			t.Fatalf("最终游戏参数缺少 %q: %v", want, gameArgs)
		}
	}
}

// TestGlobalMemoryPresetFullscreenResolutionReachFinalCommand 验证全局内存、
// 全局 JVM 预设、全屏与分辨率同样进入真实启动计划/参数。
func TestGlobalMemoryPresetFullscreenResolutionReachFinalCommand(t *testing.T) {
	stubFinalCommandSettings(t)
	testSvc.launchSettingString = func(key, fallback string) string {
		if key == settings.KeyLaunchJVMPreset {
			return "zgc"
		}
		return fallback
	}
	testSvc.launchSettingInt = func(key string, fallback int) int {
		switch key {
		case settings.KeyLaunchMaxMemoryMb:
			return 6144
		case settings.KeyLaunchResolutionWidth:
			return 1600
		case settings.KeyLaunchResolutionHeight:
			return 900
		case settings.KeyLaunchMinMemoryMb:
			return 0
		default:
			return fallback
		}
	}
	args, _, plan := captureFinalCommand(t, InstanceLaunchConfig{
		MemoryMode: MemoryFollowGlobal, MemoryMB: 4096,
		JVMMode: JVMFollowGlobal, JVMArgs: "-XX:+UseShenandoahGC",
	})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-Xmx6144M") || !strings.Contains(joined, "-XX:+UseZGC") {
		t.Fatalf("全局内存/预设未进入最终 exec 参数: %s", joined)
	}
	if strings.Contains(joined, "UseShenandoahGC") {
		t.Fatalf("跟随全局模式不应使用实例 JVM 参数: %s", joined)
	}
	gameArgs := argumentValues(plan.GameArguments)
	for _, want := range []string{"--fullscreen", "--width", "1600", "--height", "900"} {
		if !containsString(gameArgs, want) {
			t.Fatalf("全局窗口参数缺少 %q: %v", want, gameArgs)
		}
	}
}

func argumentValues(parts []ArgumentPart) []string {
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		result = append(result, part.Value)
	}
	return result
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
