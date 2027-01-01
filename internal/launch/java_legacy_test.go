package launch

import (
	"errors"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/gamejava"
)

// TestLegacyJavaMajorForRelease 验证没有 javaVersion 的旧正式版仍能得到
// 明确的 Java 8 基线，而较新版本、快照和加载器版本 id 不会被误判。
func TestLegacyJavaMajorForRelease(t *testing.T) {
	for _, testCase := range []struct {
		version string
		want    int
	}{
		{"1.7.10", 8},
		{"1.8.9", 8},
		{"1.12.2", 8},
		{"1.16.5", 8},
		{"1.17", 0},
		{"1.20.1", 0},
		{"26.4.1", 0},
		{"1.7.10-forge-10.13.4.1614-1.7.10", 0},
		{"1.7.10-pre4", 0},
		{"", 0},
	} {
		if got := gamejava.LegacyBaselineForRelease(testCase.version); got != testCase.want {
			t.Errorf("LegacyBaselineForRelease(%q) = %d，期望 %d", testCase.version, got, testCase.want)
		}
	}
}

// TestRequiredJavaMajorOldVersionUsesBaseVersion 验证实例 MCVersion 为加载器
// 版本 id 时，旧版 Java 基线取自 BaseMCVersion；元数据明确声明的版本优先。
func TestRequiredJavaMajorOldVersionUsesBaseVersion(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	testSvc.requiredJavaMajorFor = func(string) int { return 0 }

	if got := testSvc.requiredJavaMajorForConfig(InstanceLaunchConfig{
		MCVersion:     "1.7.10-forge-10.13.4.1614-1.7.10",
		BaseMCVersion: "1.7.10",
	}, "1.7.10-forge-10.13.4.1614-1.7.10"); got != 8 {
		t.Fatalf("1.7.10 加载器实例应回退到 Java 8，实际 %d", got)
	}
	if got := testSvc.requiredJavaMajorForConfig(InstanceLaunchConfig{
		MCVersion:     "1.20.1-fabric-0.15.0",
		BaseMCVersion: "1.20.1",
	}, "1.20.1-fabric-0.15.0"); got != 0 {
		t.Fatalf("1.20.1 没有元数据声明时不应猜测 Java 基线，实际 %d", got)
	}

	testSvc.requiredJavaMajorFor = func(string) int { return 17 }
	if got := testSvc.requiredJavaMajorForConfig(InstanceLaunchConfig{
		MCVersion:     "1.16.5-forge-36.2.39",
		BaseMCVersion: "1.16.5",
	}, "1.16.5-forge-36.2.39"); got != 17 {
		t.Fatalf("元数据明确声明的要求应优先，实际 %d", got)
	}
}

// TestOldForgeReadinessRequestsJava8 验证仅有较新 Java 时，旧 Forge 实例会
// 报告缺少 Java 8（而不是把已选的 Java 25 当成可用），从而触发下载提示。
func TestOldForgeReadinessRequestsJava8(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	stubInstance(t, InstanceLaunchConfig{
		GameDirectory: "/instances/inst-test/.minecraft",
		MCVersion:     "1.7.10-forge-10.13.4.1614-1.7.10",
		BaseMCVersion: "1.7.10",
		JavaMode:      JavaFollowGlobal,
		Installed:     true,
	})
	stubGlobalJava("")
	testSvc.requiredJavaMajorFor = func(string) int { return 0 }
	var asked int
	testSvc.resolveJavaForMajor = func(major int) (string, error) {
		asked = major
		return "", errors.New("未安装 Java 8")
	}
	testSvc.resolveSelectedJavaRuntime = func() (string, error) {
		t.Fatal("旧版要求 Java 8 时不应回退到已选的 Java 25")
		return "/runtimes/java-25/bin/java", nil
	}

	readiness, appErr := testSvc.ResolveInstanceJavaReadiness("inst-test")
	if appErr != nil {
		t.Fatalf("就绪检查失败：%v", appErr)
	}
	if asked != 8 {
		t.Fatalf("应请求 Java 8，实际 %d", asked)
	}
	if readiness.Ready || readiness.RequiredJavaMajor != 8 || readiness.Source != JavaSourceMissing {
		t.Fatalf("应报告缺少 Java 8，实际 %+v", readiness)
	}
	if !strings.Contains(readiness.Message, "Java 8") {
		t.Fatalf("提示应说明需要 Java 8，实际 %q", readiness.Message)
	}

	// 真实启动解析必须与预检一致：无 Java 8 时也应以 Java 8 为要求阻止启动。
	if _, startErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"}); startErr == nil {
		t.Fatal("缺少 Java 8 时应阻止启动")
	} else if !strings.Contains(startErr.Message, "Java 8") {
		t.Fatalf("启动错误应说明缺少 Java 8，实际 %q", startErr.Message)
	}
}

// TestOldForgeAutoMatchesInstalledJava8 验证安装 Java 8 后，旧 Forge 实例
// 会自动匹配到 Java 8，而不是继续用较新的全局/已选运行时。
func TestOldForgeAutoMatchesInstalledJava8(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	stubInstance(t, InstanceLaunchConfig{
		GameDirectory: "/instances/inst-test/.minecraft",
		MCVersion:     "1.7.10-forge-10.13.4.1614-1.7.10",
		BaseMCVersion: "1.7.10",
		JavaMode:      JavaFollowGlobal,
		Installed:     true,
	})
	stubGlobalJava("")
	testSvc.requiredJavaMajorFor = func(string) int { return 0 }
	testSvc.resolveJavaForMajor = func(major int) (string, error) {
		if major != 8 {
			return "", errors.New("只安装了 Java 8")
		}
		return "/runtimes/java-8/bin/java", nil
	}
	testSvc.resolveSelectedJavaRuntime = func() (string, error) {
		t.Fatal("自动匹配 Java 8 成功后不应回退到已选运行时")
		return "", nil
	}

	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"})
	if appErr != nil {
		t.Fatalf("解析启动请求失败：%v", appErr)
	}
	if request.JavaPath != "/runtimes/java-8/bin/java" {
		t.Fatalf("应选择 Java 8，实际 %q", request.JavaPath)
	}
}
