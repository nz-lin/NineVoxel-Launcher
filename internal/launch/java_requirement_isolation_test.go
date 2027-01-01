package launch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/settings"
)

func writeJavaRequirementVersion(t *testing.T, coreRoot, versionID string, major int) {
	t.Helper()
	dir := filepath.Join(coreRoot, "versions", versionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"id":%q,"type":"release","mainClass":"example.Main","javaVersion":{"majorVersion":%d}}`, versionID, major)
	if err := os.WriteFile(filepath.Join(dir, versionID+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestJavaRequirementResolvedFromEachInstanceCore 验证两个实例各自启动的
// 版本声明（Java 17 / Java 21）分别从自己的 CoreDirectory 解析；即使共享
// resource-root 路径无法提供结果，也不影响实例启动/就绪检查。
func TestJavaRequirementResolvedFromEachInstanceCore(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()
	oldCore := testSvc.requiredJavaMajorForCore
	defer func() { testSvc.requiredJavaMajorForCore = oldCore }()

	base := t.TempDir()
	coreA := filepath.Join(base, "instances", "inst-a", "core")
	coreB := filepath.Join(base, "instances", "inst-b", "core")
	writeJavaRequirementVersion(t, coreA, "mc-17", 17)
	writeJavaRequirementVersion(t, coreB, "mc-21", 21)

	// 兼容路径若被实例路径误用会直接失败：实例解析必须使用 CoreDirectory。
	testSvc.requiredJavaMajorFor = func(versionID string) int {
		t.Fatalf("带 CoreDirectory 的实例不应回退共享核心解析 Java 要求（version=%s）", versionID)
		return 0
	}
	testSvc.resolveInstanceLaunchConfig = func(instanceID string) (InstanceLaunchConfig, error) {
		switch instanceID {
		case "inst-a":
			return InstanceLaunchConfig{
				GameDirectory: filepath.Join(base, "instances", "inst-a", ".minecraft"),
				CoreDirectory: coreA, MCVersion: "mc-17", JavaMode: JavaFollowGlobal, Installed: true,
			}, nil
		case "inst-b":
			return InstanceLaunchConfig{
				GameDirectory: filepath.Join(base, "instances", "inst-b", ".minecraft"),
				CoreDirectory: coreB, MCVersion: "mc-21", JavaMode: JavaFollowGlobal, Installed: true,
			}, nil
		default:
			return InstanceLaunchConfig{}, fmt.Errorf("unknown instance %s", instanceID)
		}
	}
	testSvc.launchSettingString = func(key, fallback string) string {
		if key == settings.KeyLaunchJavaPath {
			return ""
		}
		return fallback
	}
	testSvc.launchSettingInt = func(string, int) int { return 4096 }
	testSvc.launchSettingBool = func(_ string, fallback bool) bool { return fallback }
	requested := make([]int, 0, 2)
	testSvc.resolveJavaForMajor = func(major int) (string, error) {
		requested = append(requested, major)
		return fmt.Sprintf("/runtimes/java-%d/bin/java", major), nil
	}
	testSvc.resolveSelectedJavaRuntime = func() (string, error) {
		t.Fatal("应按实例核心声明的 Java 大版本自动匹配，不应回退到已选运行时")
		return "", nil
	}

	for _, testCase := range []struct {
		instanceID string
		wantMajor  int
	}{{"inst-a", 17}, {"inst-b", 21}} {
		readiness, appErr := testSvc.ResolveInstanceJavaReadiness(testCase.instanceID)
		if appErr != nil {
			t.Fatalf("%s 就绪检查失败: %v", testCase.instanceID, appErr)
		}
		if !readiness.Ready || readiness.RequiredJavaMajor != testCase.wantMajor || readiness.Source != JavaSourceAutoMajor {
			t.Fatalf("%s 应报告 Java %d 自动匹配，实际 %+v", testCase.instanceID, testCase.wantMajor, readiness)
		}
		request, launchErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: testCase.instanceID})
		if launchErr != nil {
			t.Fatalf("%s 启动请求解析失败: %s", testCase.instanceID, launchErr.Message)
		}
		wantPath := fmt.Sprintf("/runtimes/java-%d/bin/java", testCase.wantMajor)
		if request.JavaPath != wantPath {
			t.Fatalf("%s Java 路径 = %q，期望 %q", testCase.instanceID, request.JavaPath, wantPath)
		}
	}
	if len(requested) < 4 || requested[0] != 17 || requested[1] != 17 || requested[2] != 21 || requested[3] != 21 {
		t.Fatalf("就绪检查与启动应分别按各实例核心要求匹配 Java，实际请求序列 %v", requested)
	}
}

// TestJavaRequirementLegacyFallbackWithoutCoreDirectory 验证非实例/旧夹具
// （没有 CoreDirectory）仍走原有兼容入口，不破坏现有调用方。
func TestJavaRequirementLegacyFallbackWithoutCoreDirectory(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()
	oldCore := testSvc.requiredJavaMajorForCore
	defer func() { testSvc.requiredJavaMajorForCore = oldCore }()
	testSvc.requiredJavaMajorForCore = func(coreRoot, versionID string) int {
		t.Fatalf("没有 CoreDirectory 时不应走实例核心解析: core=%s version=%s", coreRoot, versionID)
		return 0
	}
	testSvc.requiredJavaMajorFor = func(versionID string) int { return 8 }
	if got := testSvc.requiredJavaMajorForConfig(InstanceLaunchConfig{MCVersion: "legacy"}, "legacy"); got != 8 {
		t.Fatalf("兼容路径应返回旧解析器结果 8，实际 %d", got)
	}
}

// TestMissingRequiredJavaMajorBlocksInsteadOfUsingHigherVersion 验证严格策略：
// 要求 Java 17 但只有 Java 21 时，就绪检查与真实启动共享同一解析结果并阻止
// 启动，提示需要 Java 17；绝不显示 Java 17 却实际回退到已选的 Java 21。
func TestMissingRequiredJavaMajorBlocksInsteadOfUsingHigherVersion(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()
	stubInstance(t, InstanceLaunchConfig{
		GameDirectory: "/instances/inst-test/.minecraft",
		MCVersion:     "1.20.1",
		JavaMode:      JavaFollowGlobal,
		Installed:     true,
	})
	stubGlobalJava("")
	testSvc.requiredJavaMajorFor = func(string) int { return 17 }
	testSvc.resolveJavaForMajor = func(int) (string, error) {
		return "", fmt.Errorf("未找到 Java 17 运行时")
	}
	testSvc.resolveSelectedJavaRuntime = func() (string, error) {
		t.Fatal("严格策略下缺少要求的大版本不得回退到已选的 Java 21")
		return "/runtimes/java-21/bin/java", nil
	}

	readiness, appErr := testSvc.ResolveInstanceJavaReadiness("inst-test")
	if appErr != nil {
		t.Fatalf("就绪检查本身不应返回系统错误: %v", appErr)
	}
	if readiness.Ready || readiness.RequiredJavaMajor != 17 || readiness.Source != JavaSourceMissing {
		t.Fatalf("缺少 Java 17 时应未就绪且报告要求 17，实际 %+v", readiness)
	}
	if !strings.Contains(readiness.Message, "Java 17") {
		t.Fatalf("就绪提示应明确需要 Java 17，实际 %q", readiness.Message)
	}
	request, launchErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"})
	if launchErr == nil {
		t.Fatalf("缺少 Java 17 时启动必须被阻止，实际返回请求 %+v", request)
	}
	if !strings.Contains(launchErr.Message, "Java 17") {
		t.Fatalf("启动错误应明确需要 Java 17，实际 %q", launchErr.Message)
	}
}
