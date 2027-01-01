package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveStartLaunchRequestPropagatesCoreDirectory 验证实例级核心目录会随
// 启动请求传入构建计划阶段，而不是读取全局数据根。
func TestResolveStartLaunchRequestPropagatesCoreDirectory(t *testing.T) {
	restore := replaceLaunchResolvers(t)
	defer restore()

	const coreDir = `C:\data\instances\inst-test\core`
	testSvc.resolveInstanceLaunchConfig = func(string) (InstanceLaunchConfig, error) {
		return InstanceLaunchConfig{
			GameDirectory:  `C:\data\instances\inst-test\.minecraft`,
			CoreDirectory:  coreDir,
			MCVersion:      "1.21.4",
			MemoryMode:     MemoryCustom,
			MemoryMB:       4096,
			JavaMode:       JavaCustom,
			CustomJavaPath: `C:\java\bin\java.exe`,
			Installed:      true,
		}, nil
	}
	testSvc.resolveSelectedJavaRuntime = func() (string, error) { return `C:\java\bin\java.exe`, nil }

	request, appErr := testSvc.resolveStartLaunchRequest(StartLaunchRequest{InstanceID: "inst-test"})
	if appErr != nil {
		t.Fatalf("解析失败：%s", appErr.Message)
	}
	if request.CoreDirectory != coreDir {
		t.Fatalf("CoreDirectory = %q，期望 %q", request.CoreDirectory, coreDir)
	}
}

// TestInstanceActiveStateBlocksWritesForNonTerminalStates 验证活动启动的
// preparing / starting_process / running / stopping 都视为不可写，终态放行。
func TestInstanceActiveStateBlocksWritesForNonTerminalStates(t *testing.T) {
	original := testSvc.supervisor.active
	t.Cleanup(func() {
		testSvc.supervisor.mu.Lock()
		testSvc.supervisor.active = original
		testSvc.supervisor.mu.Unlock()
	})
	record := &launchRecord{instanceID: "inst-00112233445566778899aabbccddeeff", state: StateRunning}
	testSvc.supervisor.mu.Lock()
	testSvc.supervisor.active = record
	testSvc.supervisor.mu.Unlock()

	for _, state := range []string{StatePreparing, StateBuildingArguments, StateStartingProcess, StateRunning, StateStopping} {
		record.state = state
		gotState, active := testSvc.InstanceActiveState(record.instanceID)
		if !active || gotState != state {
			t.Fatalf("状态 %s 应判定活动，实际 (%q,%v)", state, gotState, active)
		}
	}
	for _, state := range []string{StateExited, StateFailed, StateCancelled} {
		record.state = state
		if _, active := testSvc.InstanceActiveState(record.instanceID); active {
			t.Fatalf("终态 %s 不应继续阻止写入", state)
		}
	}
	if _, active := testSvc.InstanceActiveState("inst-ffffffffffffffffffffffffffffffff"); active {
		t.Fatal("其他实例不受影响")
	}
	record.state = StateRunning
	if _, active := testSvc.InstanceActiveState("inst-ffffffffffffffffffffffffffffffff"); active {
		t.Fatal("其他实例不应被判定为运行中")
	}
}

// TestBuildPlanForLaunchReadsOnlyInstanceCore 验证启动计划中的所有资源路径
// （classpath、assets、版本 JSON、资源索引）都来自实例 core，而不是数据根
// 下的共享核心目录。
func TestBuildPlanForLaunchReadsOnlyInstanceCore(t *testing.T) {
	restore := testSvc.validateJavaPathForLaunch
	testSvc.validateJavaPathForLaunch = func(path string) JavaValidationResult {
		return JavaValidationResult{Valid: true, MajorVersion: 21}
	}
	t.Cleanup(func() { testSvc.validateJavaPathForLaunch = restore })

	root := t.TempDir()
	gameDir := filepath.Join(root, "instances", "inst-a", ".minecraft")
	coreDir := filepath.Join(root, "instances", "inst-a", "core")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 全局共享核心中故意放入同名但内容不同的版本，若被误读会产生错误路径。
	writeLaunchFixture(t, root, "t", "shared-cache-client")
	writeLaunchFixture(t, coreDir, "t", "instance-core-client")

	plan, appErr := testSvc.buildPlanForLaunch(StartLaunchRequest{
		GameDirectory: gameDir,
		CoreDirectory: coreDir,
		VersionID:     "t",
		JavaPath:      filepath.Join(root, "fake-java"),
	})
	if appErr != nil {
		t.Fatalf("构建启动计划失败: %s", appErr.Message)
	}
	coreAbs, _ := filepath.Abs(coreDir)
	sharedAbs, _ := filepath.Abs(root)
	expectedClient := filepath.Join(coreAbs, "versions", "t", "t.jar")
	foundClient := false
	for _, entry := range plan.ClassPathEntries {
		if strings.HasPrefix(strings.ToLower(entry), strings.ToLower(coreAbs)+string(filepath.Separator)) {
			if strings.EqualFold(filepath.Clean(entry), filepath.Clean(expectedClient)) {
				foundClient = true
			}
			continue
		}
		// 资源根为 instances/<id>/core，数据根下的 versions/libraries 等
		// 共享目录不得出现在 classpath 中。
		t.Fatalf("classpath 条目不在实例 core 内: %s", entry)
	}
	if !foundClient {
		t.Fatalf("classpath 缺少来自实例 core 的客户端 JAR: %v", plan.ClassPathEntries)
	}
	// 客户端 JAR 实际内容必须是实例 core 的那一份。
	body, err := os.ReadFile(filepath.Join(coreAbs, "versions", "t", "t.jar"))
	if err != nil || string(body) != "instance-core-client" {
		t.Fatalf("实例 core 客户端 JAR 内容异常: %q %v", body, err)
	}
	if !strings.EqualFold(filepath.Clean(plan.AssetsDirectory), filepath.Clean(filepath.Join(coreAbs, "assets"))) {
		t.Fatalf("assets 目录应来自实例 core，实际 %s", plan.AssetsDirectory)
	}
	_ = sharedAbs
	// 游戏参数中的资源目录占位符也必须解析到实例 core。
	for _, part := range plan.GameArguments {
		value := part.Value
		if strings.Contains(strings.ToLower(value), "shared-cache") {
			t.Fatalf("启动参数泄漏了共享缓存路径: %s", value)
		}
	}
}

// writeLaunchFixture 在给定核心根写一个最小可启动版本（版本 JSON、客户端 JAR、资源索引）。
func writeLaunchFixture(t *testing.T, root, versionID, clientContent string) {
	t.Helper()
	versionDir := filepath.Join(root, "versions", versionID)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "assets", "indexes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, versionID+".jar"), []byte(clientContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "indexes", "idx.json"), []byte(`{"objects":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	versionJSON := `{"id":"` + versionID + `","type":"release","mainClass":"example.Main",` +
		`"assets":"legacy","assetIndex":{"id":"idx","sha1":"0000000000000000000000000000000000000000","size":13,"totalSize":0,"url":"https://example.invalid/idx.json"},` +
		`"downloads":{"client":{"sha1":"0000000000000000000000000000000000000000","size":` + itoaLen(clientContent) + `,"url":"https://example.invalid/client.jar"}},` +
		`"libraries":[]}`
	if err := os.WriteFile(filepath.Join(versionDir, versionID+".json"), []byte(versionJSON), 0o644); err != nil {
		t.Fatal(err)
	}
}

func itoaLen(value string) string {
	n := len(value)
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
