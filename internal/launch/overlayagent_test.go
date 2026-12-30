package launch

import (
	"archive/zip"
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
}

// TestInjectOverlayAgentArgumentsOrder 验证 -javaagent 与版本属性插入在入口类之前，
// 入口类仍是最后一个参数，且不破坏原有 -cp 结构。
func TestInjectOverlayAgentArgumentsOrder(t *testing.T) {
	args := []string{"-Xmx2G", "-cp", "a:b", launcherPartMainClass}
	jarPath := "/tmp/overlay/ninevoxel-overlay-agent.jar"

	injected := injectOverlayAgentArguments(args, jarPath)
	if len(injected) != len(args)+2 {
		t.Fatalf("注入后参数数量不符: %v", injected)
	}
	if injected[len(injected)-1] != launcherPartMainClass {
		t.Fatalf("入口类应是最后一个参数: %v", injected)
	}
	wantAgent := "-javaagent:" + jarPath
	foundAgent := false
	foundVersion := false
	for index, arg := range injected {
		if arg == wantAgent {
			foundAgent = true
		}
		if arg == overlayAgentVersionArg {
			foundVersion = true
		}
		if index > len(injected)-3 && arg != wantAgent && arg != overlayAgentVersionArg && arg != launcherPartMainClass {
			t.Fatalf("入口类前出现了非 JVM 选项: %v", injected)
		}
	}
	if !foundAgent {
		t.Fatalf("缺少 %q: %v", wantAgent, injected)
	}
	if !foundVersion {
		t.Fatalf("缺少 %q: %v", overlayAgentVersionArg, injected)
	}
	// 入口类之前的倒数第三项仍是原 -cp 值。
	if injected[len(injected)-4] != "a:b" {
		t.Fatalf("-cp 值不应被移动: %v", injected)
	}
}

// TestInjectOverlayAgentArgumentsEmptyJarKeepsArgs 验证 jar 路径为空时原样返回。
func TestInjectOverlayAgentArgumentsEmptyJarKeepsArgs(t *testing.T) {
	args := []string{"-Xmx2G", "-cp", "a:b", launcherPartMainClass}
	injected := injectOverlayAgentArguments(args, "")
	if len(injected) != len(args) {
		t.Fatalf("空 jar 路径不应修改参数: %v", injected)
	}
	for index := range args {
		if injected[index] != args[index] {
			t.Fatalf("空 jar 路径不应修改参数: %v", injected)
		}
	}
}

// TestInGameOverlayEnabledReadsLaunchSetting 验证覆盖层开关读取 launch.inGameOverlay，且缺省为开启。
func TestInGameOverlayEnabledReadsLaunchSetting(t *testing.T) {
	oldBool := launchSettingBool
	t.Cleanup(func() { launchSettingBool = oldBool })

	var gotKey string
	var gotFallback bool
	launchSettingBool = func(key string, fallback bool) bool {
		gotKey = key
		gotFallback = fallback
		return false
	}
	if inGameOverlayEnabled() {
		t.Fatalf("launchSettingBool 返回 false 时覆盖层应关闭")
	}
	if gotKey != settings.KeyLaunchInGameOverlay {
		t.Fatalf("读取的设置键 = %q，期望 %q", gotKey, settings.KeyLaunchInGameOverlay)
	}
	if !gotFallback {
		t.Fatalf("缺省回退应为 true")
	}
}
