package launch

import (
	"strings"
	"testing"
)

func legacyWindowPlan(t *testing.T, id string, args []string) *LaunchPlan {
	t.Helper()
	root := t.TempDir()
	writeVersionJSON(t, root, id, `{"id":"`+id+`","type":"release","mainClass":"net.minecraft.launchwrapper.Launch"}`)
	writeClientJar(t, root, id, id)
	prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID: id, MainClass: "net.minecraft.launchwrapper.Launch", ClientJarID: id,
		MinecraftArguments: "--username ${auth_player_name} --session ${auth_session} --gameDir ${game_directory}",
	}
	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, args)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr.Message)
	}
	return plan
}

func TestLegacyAppletWindowUsesGlobalResolutionForPre16(t *testing.T) {
	for _, id := range []string{
		"1.0", "1.1", "1.2.1", "1.2.2", "1.2.3", "1.2.4", "1.2.5",
		"1.3.1", "1.3.2", "1.4.2", "1.4.4", "1.4.5", "1.4.6", "1.4.7",
		"1.5.1", "1.5.2",
	} {
		t.Run(id, func(t *testing.T) {
			plan := legacyWindowPlan(t, id, []string{"--width", "1440", "--height", "900", "--fullscreen"})
			if plan.LegacyAppletWindow == nil {
				t.Fatal("1.6 以前的原版应由 Applet 包装器控制窗口")
			}
			if plan.LegacyAppletWindow.Width != 1440 || plan.LegacyAppletWindow.Height != 900 || !plan.LegacyAppletWindow.Maximized {
				t.Fatalf("窗口设置未使用全局值: %+v", plan.LegacyAppletWindow)
			}
			script, scriptErr := buildPlanLaunchScript(plan)
			if scriptErr != nil {
				t.Fatalf("生成启动脚本失败: %v", scriptErr.Message)
			}
			for _, want := range []string{
				"legacyWindowMode applet\n",
				"legacyWindowWidth 1440\n",
				"legacyWindowHeight 900\n",
				"legacyWindowMaximized true\n",
			} {
				if !strings.Contains(script, want) {
					t.Fatalf("启动脚本缺少 %q:\n%s", want, script)
				}
			}
			if !strings.HasSuffix(script, "legacyWindowMaximized true\nlaunch\n") {
				t.Fatalf("窗口配置必须在 launch 指令之前发送:\n%s", script)
			}
		})
	}
}

func TestLegacyAppletWindowFallsBackToOfficialDefaults(t *testing.T) {
	plan := legacyWindowPlan(t, "1.4.7", nil)
	if plan.LegacyAppletWindow == nil || plan.LegacyAppletWindow.Width != defaultResolutionWidth || plan.LegacyAppletWindow.Height != defaultResolutionHeight || plan.LegacyAppletWindow.Maximized {
		t.Fatalf("无附加宽高时应使用默认窗口规格: %+v", plan.LegacyAppletWindow)
	}
}

func TestLegacyAppletWindowDoesNotAffect16AndNewerOrModdedIDs(t *testing.T) {
	for _, id := range []string{"1.6.4", "1.12.2", "1.7.10-forge", "1.4.7-forge"} {
		t.Run(id, func(t *testing.T) {
			plan := legacyWindowPlan(t, id, []string{"--width", "1440", "--height", "900"})
			if plan.LegacyAppletWindow != nil {
				t.Fatalf("%s 不应套用原版旧 Applet 包装器: %+v", id, plan.LegacyAppletWindow)
			}
			script, scriptErr := buildPlanLaunchScript(plan)
			if scriptErr != nil {
				t.Fatal(scriptErr.Message)
			}
			if strings.Contains(script, "legacyWindowMode") {
				t.Fatalf("普通启动脚本不应带旧版窗口指令:\n%s", script)
			}
		})
	}
}

func TestBuildLegacyScriptRejectsInvalidWindowSize(t *testing.T) {
	if _, err := buildLaunchScriptWithWindow("Main", nil, &LegacyAppletWindowSpec{Width: 0, Height: 900}); err == nil {
		t.Fatal("非法窗口尺寸不得发送给引导器")
	}
}

func TestLegacyForge152UsesInProcessWindowResize(t *testing.T) {
	plan := legacyWindowPlan(t, "1.5.2-forge-7.8.1.738",
		[]string{"--width", "1440", "--height", "900"})
	if plan.LegacyAppletWindow != nil {
		t.Fatalf("Forge 1.5.2 不能套用原版 Applet 包装器，否则会绕过 FML：%+v", plan.LegacyAppletWindow)
	}
	if plan.LegacyWindowResize == nil ||
		plan.LegacyWindowResize.Width != 1440 || plan.LegacyWindowResize.Height != 900 {
		t.Fatalf("Forge 1.5.2 应请求进程内窗口调整：%+v", plan.LegacyWindowResize)
	}
	script, scriptErr := buildPlanLaunchScript(plan)
	if scriptErr != nil {
		t.Fatalf("生成启动脚本失败: %v", scriptErr.Message)
	}
	for _, want := range []string{
		"legacyWindowMode resize\n",
		"legacyWindowWidth 1440\n",
		"legacyWindowHeight 900\n",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("启动脚本缺少 %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "legacyWindowMode applet") {
		t.Fatalf("Forge 1.5.2 不应发送 Applet 模式：\n%s", script)
	}
}

func TestLegacyForgeWindowResizeDoesNotAffectOtherVersions(t *testing.T) {
	for _, id := range []string{"1.5.2", "1.4.7-forge", "1.7.10-forge-10.13.4.1614"} {
		t.Run(id, func(t *testing.T) {
			plan := legacyWindowPlan(t, id, []string{"--width", "1440", "--height", "900"})
			if plan.LegacyWindowResize != nil {
				t.Fatalf("%s 不应使用 Forge 1.5.2 的窗口调整：%+v", id, plan.LegacyWindowResize)
			}
		})
	}
}
