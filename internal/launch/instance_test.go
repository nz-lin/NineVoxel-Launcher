package launch

import (
	"errors"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/settings"
)

func TestWithMaxHeapUsesInstanceMemory(t *testing.T) {
	args := withMaxHeap([]string{
		"-XX:+UseG1GC",
		"-Xmx2G",
		"-Xmx",
		"3G",
		"-XX:MaxHeapSize=4G",
		"-Dfoo=bar",
	}, 6144)

	expected := []string{"-XX:+UseG1GC", "-Dfoo=bar", "-Xmx6144M"}
	if len(args) != len(expected) {
		t.Fatalf("参数数量 = %d，期望 %d：%#v", len(args), len(expected), args)
	}
	for index := range expected {
		if args[index] != expected[index] {
			t.Fatalf("参数[%d] = %q，期望 %q", index, args[index], expected[index])
		}
	}
}

func TestResolveStartLaunchRequestUsesInstanceConfiguration(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	testSvc.resolveInstanceLaunchConfig = func(id string) (InstanceLaunchConfig, error) {
		if id != "inst-test" {
			t.Fatalf("实例 id = %q", id)
		}
		return InstanceLaunchConfig{
			GameDirectory:       `C:\instances\inst-test\.minecraft`,
			MCVersion:           "1.21.4",
			MemoryMode:          MemoryCustom,
			MemoryMB:            6144,
			JVMMode:             JVMCustom,
			JVMArgs:             "-XX:+UseG1GC -Xmx2G",
			JavaMode:            JavaManaged,
			CustomJavaRuntimeID: "runtime-test",
			Installed:           true,
		}, nil
	}
	testSvc.resolveJavaRuntimeByID = func(id string) (string, error) {
		if id != "runtime-test" {
			t.Fatalf("runtime id = %q", id)
		}
		return `C:\runtimes\test\bin\java.exe`, nil
	}

	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{
		InstanceID:        "inst-test",
		JavaPath:          `C:\ignored\java.exe`,
		GameDirectory:     `C:\ignored`,
		VersionID:         "ignored",
		MemoryMB:          1024,
		AdditionalJvmArgs: []string{"-Dfoo=bar"},
	})
	if appErr != nil {
		t.Fatalf("解析失败：%s", appErr.Message)
	}
	if request.GameDirectory != `C:\instances\inst-test\.minecraft` || request.VersionID != "1.21.4" {
		t.Fatalf("实例目录或版本未覆盖：%#v", request)
	}
	if request.JavaPath != `C:\runtimes\test\bin\java.exe` {
		t.Fatalf("Java 路径 = %q", request.JavaPath)
	}
	if request.MemoryMB != 6144 {
		t.Fatalf("内存 = %d", request.MemoryMB)
	}
	// 顺序：本次请求附加 → 实例自定义 → 统一追加的 -Xmx。
	// 实例参数现在排在请求附加之后（旧实现是之前），因为模式化之后
	// 「实例配置」被明确当作比临时附加更"持久"的一层。
	if len(request.AdditionalJvmArgs) != 3 ||
		request.AdditionalJvmArgs[0] != "-Dfoo=bar" ||
		request.AdditionalJvmArgs[1] != "-XX:+UseG1GC" ||
		request.AdditionalJvmArgs[2] != "-Xmx6144M" {
		t.Fatalf("JVM 参数 = %#v", request.AdditionalJvmArgs)
	}
}

func TestResolveStartLaunchRequestFallsBackToGlobalJava(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	testSvc.launchSettingString = func(key, fallback string) string {
		switch key {
		case "launch.javaPath":
			return `C:\global\bin\java.exe`
		default:
			return fallback
		}
	}
	testSvc.launchSettingInt = func(key string, fallback int) int { return 8192 }

	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{
		GameDirectory: `C:\game`,
		VersionID:     "1.20.1",
	})
	if appErr != nil {
		t.Fatalf("解析失败：%s", appErr.Message)
	}
	if request.JavaPath != `C:\global\bin\java.exe` || request.MemoryMB != 8192 {
		t.Fatalf("全局 Java/内存未生效：%#v", request)
	}
}

func TestResolveStartLaunchRequestRejectsUninstalledInstance(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	testSvc.resolveInstanceLaunchConfig = func(string) (InstanceLaunchConfig, error) {
		return InstanceLaunchConfig{Installed: false}, nil
	}

	_, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"})
	if appErr == nil || appErr.Code != ErrorCodeLaunchRequest {
		t.Fatalf("期望 LAUNCH_REQUEST_001，实际 %#v", appErr)
	}
}

func TestResolveStartLaunchRequestReportsMissingJava(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	testSvc.launchSettingString = func(string, string) string { return "" }
	testSvc.resolveSelectedJavaRuntime = func() (string, error) {
		return "", errors.New("没有 Java")
	}

	_, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{
		GameDirectory: `C:\game`,
		VersionID:     "1.20.1",
	})
	if appErr == nil || appErr.Code != ErrorCodeLaunchRequest {
		t.Fatalf("期望 LAUNCH_REQUEST_001，实际 %#v", appErr)
	}
}

func replaceLaunchResolvers(t *testing.T) func() {
	t.Helper()
	oldInstance := testSvc.resolveInstanceLaunchConfig
	oldSelected := testSvc.resolveSelectedJavaRuntime
	oldRuntime := testSvc.resolveJavaRuntimeByID
	oldMajor := testSvc.resolveJavaForMajor
	oldRequired := testSvc.requiredJavaMajorFor
	oldRequiredCore := testSvc.requiredJavaMajorForCore
	oldString := testSvc.launchSettingString
	oldInt := testSvc.launchSettingInt
	oldBool := testSvc.launchSettingBool
	return func() {
		testSvc.resolveInstanceLaunchConfig = oldInstance
		testSvc.resolveSelectedJavaRuntime = oldSelected
		testSvc.resolveJavaRuntimeByID = oldRuntime
		testSvc.resolveJavaForMajor = oldMajor
		testSvc.requiredJavaMajorFor = oldRequired
		testSvc.requiredJavaMajorForCore = oldRequiredCore
		testSvc.launchSettingString = oldString
		testSvc.launchSettingInt = oldInt
		testSvc.launchSettingBool = oldBool
	}
}

// TestResolveStartLaunchRequestAppliesPersistedLaunchSettings 验证持久化的
// 最小内存下限、JVM 预设、全屏与分辨率真正进入启动请求参数。
func TestResolveStartLaunchRequestAppliesPersistedLaunchSettings(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()
	testSvc.launchSettingString = func(key, fallback string) string {
		switch key {
		case settings.KeyLaunchJVMPreset:
			return "aikar"
		case settings.KeyLaunchJavaPath:
			return `C:\global\bin\java.exe`
		default:
			return fallback
		}
	}
	testSvc.launchSettingInt = func(key string, fallback int) int {
		switch key {
		case settings.KeyLaunchMinMemoryMb:
			return 4096
		case settings.KeyLaunchResolutionWidth:
			return 1280
		case settings.KeyLaunchResolutionHeight:
			return 720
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
	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{
		GameDirectory: `C:\game`,
		VersionID:     "1.20.1",
		MemoryMB:      1024,
	})
	if appErr != nil {
		t.Fatalf("解析失败：%s", appErr.Message)
	}
	if request.MemoryMB != 4096 {
		t.Fatalf("最小内存下限未生效: %d", request.MemoryMB)
	}
	joined := strings.Join(request.AdditionalJvmArgs, " ")
	if !strings.Contains(joined, "-XX:+UseG1GC") || !strings.Contains(joined, "-XX:G1HeapRegionSize=8M") || !strings.Contains(joined, "-Xmx4096M") {
		t.Fatalf("Aikar 预设/最大堆未进入 JVM 参数: %v", request.AdditionalJvmArgs)
	}
	gameArgs := strings.Join(request.AdditionalGameArgs, " ")
	if gameArgs != "--fullscreen --width 1280 --height 720" {
		t.Fatalf("窗口参数不符: %q", gameArgs)
	}
}
