package launch

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/settings"
)

// TestPrepareOverlayAgentWritesUsableJar 验证内嵌的覆盖层 Agent 能被落地为可读的 Jar。
func TestPrepareOverlayAgentWritesUsableJar(t *testing.T) {
	jarPath, cleanup, err := prepareOverlayAgent()
	if err != nil {
		t.Fatalf("准备覆盖层 Agent 失败: %v", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	info, statErr := os.Stat(jarPath)
	if statErr != nil {
		t.Fatalf("Agent Jar 不存在: %v", statErr)
	}
	if info.Size() == 0 {
		t.Fatal("Agent Jar 为空")
	}

	reader, zipErr := zip.OpenReader(jarPath)
	if zipErr != nil {
		t.Fatalf("Agent Jar 不是合法 zip: %v", zipErr)
	}
	defer reader.Close()

	entries := make(map[string]bool, len(reader.File))
	for _, file := range reader.File {
		entries[file.Name] = true
	}
	for _, want := range []string{
		"META-INF/MANIFEST.MF",
		"com/ninezhou/ninevoxel/overlay/OverlayAgent.class",
		"com/ninezhou/ninevoxel/overlay/OverlayHotkey.class",
		"com/ninezhou/ninevoxel/overlay/OverlayUi.class",
		"com/ninezhou/ninevoxel/overlay/OverlayRuntime.class",
		"com/ninezhou/ninevoxel/overlay/OverlayConfig.class",
		"com/ninezhou/ninevoxel/overlay/MinecraftAccess.class",
		"com/ninezhou/ninevoxel/overlay/AbstractModernGlBackend.class",
		"com/ninezhou/ninevoxel/overlay/ModernGlBackend.class",
		"com/ninezhou/ninevoxel/overlay/SdlGlBackend.class",
		"com/ninezhou/ninevoxel/overlay/RenderPearlBackend.class",
		"com/ninezhou/ninevoxel/overlay/LegacyGlBackend.class",
		"com/ninezhou/ninevoxel/overlay/overlay.vert.spv",
		"com/ninezhou/ninevoxel/overlay/overlay.frag.spv",
		"com/ninezhou/ninevoxel/overlay/asm/ClassReader.class",
		"com/ninezhou/ninevoxel/overlay/font.txt",
		"com/ninezhou/ninevoxel/overlay/font.png",
	} {
		if !entries[want] {
			t.Fatalf("Agent Jar 缺少 %q", want)
		}
	}
	// ASM 必须重定位到私有包，避免被游戏 classpath 上的旧版 ASM（如 Forge 1.7.10
	// 自带的 asm-all-5.0.3）遮蔽。
	if entries["org/objectweb/asm/ClassReader.class"] {
		t.Fatal("Agent Jar 不应包含未重定位的 org/objectweb/asm 类")
	}

	var manifest strings.Builder
	for _, file := range reader.File {
		if file.Name != "META-INF/MANIFEST.MF" {
			continue
		}
		rc, openErr := file.Open()
		if openErr != nil {
			t.Fatalf("读取 manifest 失败: %v", openErr)
		}
		buf, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatalf("读取 manifest 失败: %v", readErr)
		}
		manifest.Write(buf)
	}
	if !strings.Contains(manifest.String(), "Premain-Class: com.ninezhou.ninevoxel.overlay.OverlayAgent") {
		t.Fatalf("manifest 缺少 Premain-Class: %q", manifest.String())
	}

	// 桥接 Jar 必须带上 AgentHooks 的全部内部类（如 OverlayClassLoader），
	// 主 Jar 不能再包含 AgentHooks*.class，否则会与引导类路径重复定义。
	for _, name := range []string{
		"com/ninezhou/ninevoxel/overlay/AgentHooks.class",
		"com/ninezhou/ninevoxel/overlay/AgentHooks$OverlayClassLoader.class",
	} {
		if entries[name] {
			t.Fatalf("主 Jar 不应包含桥接类 %q", name)
		}
	}
	bridge := findZipEntry(t, reader.File, "META-INF/ninevoxel/overlay-bridge.jar")
	bridgeReader, bridgeErr := zip.NewReader(bytes.NewReader(bridge), int64(len(bridge)))
	if bridgeErr != nil {
		t.Fatalf("桥接 Jar 不是合法 zip: %v", bridgeErr)
	}
	bridgeEntries := make(map[string]bool, len(bridgeReader.File))
	for _, file := range bridgeReader.File {
		bridgeEntries[file.Name] = true
	}
	for _, want := range []string{
		"com/ninezhou/ninevoxel/overlay/AgentHooks.class",
		"com/ninezhou/ninevoxel/overlay/AgentHooks$OverlayClassLoader.class",
	} {
		if !bridgeEntries[want] {
			t.Fatalf("桥接 Jar 缺少 %q", want)
		}
	}
}

// findZipEntry 读取指定 zip 条目的完整字节内容。
func findZipEntry(t *testing.T, files []*zip.File, name string) []byte {
	t.Helper()
	for _, file := range files {
		if file.Name != name {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			t.Fatalf("打开 %q 失败: %v", name, err)
		}
		buf, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatalf("读取 %q 失败: %v", name, readErr)
		}
		return buf
	}
	t.Fatalf("zip 缺少 %q", name)
	return nil
}

// TestInjectOverlayAgentArgumentsOrder 验证 -javaagent 与覆盖层属性插入在入口类之前，
// 入口类仍是最后一个参数，且不破坏原有 -cp 结构。
func TestInjectOverlayAgentArgumentsOrder(t *testing.T) {
	oldString := testSvc.launchSettingString
	t.Cleanup(func() { testSvc.launchSettingString = oldString })
	testSvc.launchSettingString = func(key, fallback string) string {
		if key == settings.KeyLaunchInGameOverlayHotkey {
			return "Ctrl+Shift+O"
		}
		return fallback
	}
	oldConfigResolver := testSvc.overlayConfigPathResolver
	t.Cleanup(func() { testSvc.overlayConfigPathResolver = oldConfigResolver })
	testSvc.overlayConfigPathResolver = func() string { return `C:\data\overlay-settings.properties` }
	args := []string{"-Xmx2G", "-cp", "a:b", launcherPartMainClass}
	jarPath := "/tmp/overlay/ninevoxel-overlay-agent.jar"
	plan := &LaunchPlan{
		OverlayInstanceID:  "inst-1",
		OverlayVersionID:   "26.3",
		OverlayAccountName: "Steve 玩家",
		OverlayAccountType: "msa",
	}

	injected := testSvc.injectOverlayAgentArguments(args, jarPath, plan)
	if len(injected) != len(args)+8 {
		t.Fatalf("注入后参数数量不符: %v", injected)
	}
	if injected[len(injected)-1] != launcherPartMainClass {
		t.Fatalf("入口类应是最后一个参数: %v", injected)
	}
	wantAgent := "-javaagent:" + jarPath
	want := map[string]bool{
		wantAgent:                      true,
		testSvc.overlayAgentVersionArg: false,
		"-Dninevoxel.overlay.hotkey=Ctrl%2BShift%2BO":                          false,
		"-Dninevoxel.overlay.config=C%3A%5Cdata%5Coverlay-settings.properties": false,
		"-Dninevoxel.overlay.instanceId=inst-1":                                false,
		"-Dninevoxel.overlay.versionId=26.3":                                   false,
		"-Dninevoxel.overlay.account=Steve+%E7%8E%A9%E5%AE%B6":                 false,
		"-Dninevoxel.overlay.accountType=msa":                                  false,
	}
	for _, arg := range injected {
		if _, ok := want[arg]; ok {
			want[arg] = true
		}
	}
	for option, found := range want {
		if !found {
			t.Fatalf("缺少 %q: %v", option, injected)
		}
	}
	// 入口类之前的倒数第十项仍是原 -cp 值。
	if injected[len(injected)-10] != "a:b" {
		t.Fatalf("-cp 值不应被移动: %v", injected)
	}
}

// TestInjectOverlayAgentArgumentsSkinPixels 验证皮肤像素属性按 URL 编码注入，
// 未提供皮肤时不生成对应参数（保持参数数量不变）。
func TestInjectOverlayAgentArgumentsSkinPixels(t *testing.T) {
	oldConfigResolver := testSvc.overlayConfigPathResolver
	t.Cleanup(func() { testSvc.overlayConfigPathResolver = oldConfigResolver })
	testSvc.overlayConfigPathResolver = func() string { return "" }

	args := []string{"-Xmx2G", "-cp", "a:b", launcherPartMainClass}
	plan := &LaunchPlan{
		OverlayAccountName: "Steve",
		OverlayAccountType: "msa",
		OverlaySkinFace:    "AAEC+/8=",
		OverlaySkinHat:     "AQID/w==",
	}
	injected := testSvc.injectOverlayAgentArguments(args, "/tmp/agent.jar", plan)
	want := map[string]bool{
		"-Dninevoxel.overlay.skinFace=AAEC%2B%2F8%3D": false,
		"-Dninevoxel.overlay.skinHat=AQID%2Fw%3D%3D":  false,
	}
	for _, arg := range injected {
		if _, ok := want[arg]; ok {
			want[arg] = true
		}
	}
	for option, found := range want {
		if !found {
			t.Fatalf("缺少 %q: %v", option, injected)
		}
	}
	if injected[len(injected)-1] != launcherPartMainClass {
		t.Fatalf("入口类应是最后一个参数: %v", injected)
	}

	// 没有皮肤像素时不应注入空属性。
	noSkin := &LaunchPlan{OverlayAccountName: "Steve", OverlayAccountType: "msa"}
	for _, arg := range testSvc.injectOverlayAgentArguments(args, "/tmp/agent.jar", noSkin) {
		if strings.HasPrefix(arg, "-Dninevoxel.overlay.skinFace=") || strings.HasPrefix(arg, "-Dninevoxel.overlay.skinHat=") {
			t.Fatalf("空皮肤像素不应注入属性: %v", arg)
		}
	}
}

// TestInjectOverlayAgentArgumentsEmptyJarKeepsArgs 验证 jar 路径为空时原样返回。
func TestInjectOverlayAgentArgumentsEmptyJarKeepsArgs(t *testing.T) {
	args := []string{"-Xmx2G", "-cp", "a:b", launcherPartMainClass}
	injected := testSvc.injectOverlayAgentArguments(args, "", nil)
	if len(injected) != len(args) {
		t.Fatalf("空 jar 路径不应修改参数: %v", injected)
	}
	for index := range args {
		if injected[index] != args[index] {
			t.Fatalf("空 jar 路径不应修改参数: %v", injected)
		}
	}
}

// TestInGameOverlayEnabledRequiresConsent 验证覆盖层必须同时开启且确认风险提示才注入，
// 且两个设置项缺失时都按默认关闭处理。
func TestInGameOverlayEnabledRequiresConsent(t *testing.T) {
	oldBool := testSvc.launchSettingBool
	t.Cleanup(func() { testSvc.launchSettingBool = oldBool })

	cases := []struct {
		name    string
		enabled bool
		ack     bool
		want    bool
	}{
		{name: "默认关闭", enabled: false, ack: false, want: false},
		{name: "旧配置开启但未确认", enabled: true, ack: false, want: false},
		{name: "仅确认未开启", enabled: false, ack: true, want: false},
		{name: "开启并确认", enabled: true, ack: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := make(map[string]bool, 2)
			testSvc.launchSettingBool = func(key string, fallback bool) bool {
				calls[key] = true
				if fallback {
					t.Fatalf("设置 %q 的缺省回退应为 false", key)
				}
				switch key {
				case settings.KeyLaunchInGameOverlay:
					return tc.enabled
				case settings.KeyLaunchInGameOverlayAcknowledged:
					return tc.ack
				default:
					t.Fatalf("读取了意外的设置项 %q", key)
					return fallback
				}
			}
			if got := testSvc.inGameOverlayEnabled(); got != tc.want {
				t.Fatalf("inGameOverlayEnabled() = %v，期望 %v", got, tc.want)
			}
			if tc.enabled && !calls[settings.KeyLaunchInGameOverlay] {
				t.Fatal("未读取覆盖层开关设置")
			}
		})
	}
}
