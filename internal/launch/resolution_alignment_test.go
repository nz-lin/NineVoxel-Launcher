package launch

import (
	"encoding/json"
	"testing"
)

// TestModernWindowArgumentsUseGlobalResolutionInTemplate 验证 1.13+ 的规则模板
// 直接使用全局宽高（与 HMCL/PCL 相同），不再先展开为默认值再删掉重加。
func TestModernWindowArgumentsUseGlobalResolutionInTemplate(t *testing.T) {
	root := t.TempDir()
	id := "1.15.2"
	writeVersionJSON(t, root, id, `{"id":"1.15.2","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, id, id)

	merged := &mergedVersion{
		ID: id, MainClass: "net.minecraft.client.main.Main", ClientJarID: id,
		GameArguments: []json.RawMessage{
			[]byte(`"--username"`), []byte(`"Alex"`),
			[]byte(`{"rules":[{"action":"allow","features":{"has_custom_resolution":true}}],"value":["--width","${resolution_width}","--height","${resolution_height}"]}`),
			[]byte(`"--versionType"`), []byte(`"release"`),
		},
	}

	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, []string{"--width", "1440", "--height", "900", "--fullscreen"})
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	var widths, heights, fulls []string
	widthIndex := -1
	for index, part := range plan.GameArguments {
		switch part.Value {
		case "--width":
			widthIndex = index
			if index+1 < len(plan.GameArguments) {
				widths = append(widths, plan.GameArguments[index+1].Value)
			}
		case "--height":
			if index+1 < len(plan.GameArguments) {
				heights = append(heights, plan.GameArguments[index+1].Value)
			}
		case "--fullscreen":
			fulls = append(fulls, part.Value)
		}
	}
	if len(widths) != 1 || widths[0] != "1440" || len(heights) != 1 || heights[0] != "900" {
		t.Fatalf("模板应只包含一组全局宽高，实际 width=%v height=%v args=%+v", widths, heights, plan.GameArguments)
	}
	if widthIndex < 0 || widthIndex+3 >= len(plan.GameArguments) || plan.GameArguments[widthIndex+2].Value != "--height" {
		t.Fatalf("新式版本宽高应位于模板原来的位置，实际 args=%+v", plan.GameArguments)
	}
	if len(fulls) != 1 || plan.GameArguments[len(plan.GameArguments)-1].Value != "--fullscreen" {
		t.Fatalf("去除重复宽高时不得丢失启动器追加的 --fullscreen: %+v", plan.GameArguments)
	}
}

// TestLegacyWindowArgumentsStillUseGlobalResolution 验证没有窗口占位符的旧式
// minecraftArguments 仍由启动器追加唯一一组全局宽高。
func TestLegacyWindowArgumentsStillUseGlobalResolution(t *testing.T) {
	root := t.TempDir()
	id := "1.6.4"
	writeVersionJSON(t, root, id, `{"id":"1.6.4","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, id, id)
	prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID: id, MainClass: "net.minecraft.client.main.Main", ClientJarID: id,
		MinecraftArguments: "--username ${auth_player_name} --version ${version_name} --gameDir ${game_directory}",
	}

	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, []string{"--width", "1440", "--height", "900"})
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	values := argumentValues(plan.GameArguments)
	if got := findArgumentValueAfter(t, plan.GameArguments, "--width"); got != "1440" {
		t.Fatalf("旧式参数宽度应为全局值，实际 %q", got)
	}
	if got := findArgumentValueAfter(t, plan.GameArguments, "--height"); got != "900" {
		t.Fatalf("旧式参数高度应为全局值，实际 %q", got)
	}
	countWidth, countHeight := 0, 0
	for _, value := range values {
		if value == "--width" {
			countWidth++
		}
		if value == "--height" {
			countHeight++
		}
	}
	if countWidth != 1 || countHeight != 1 {
		t.Fatalf("旧式参数宽高应各出现一次，实际 %v", values)
	}
}

// TestResolutionOverrideValuesLastValueWins 验证内联/空格写法与后值覆盖语义。
func TestResolutionOverrideValuesLastValueWins(t *testing.T) {
	width, height := resolutionOverrideValues([]string{
		"--width=1280", "--height", "720", "--width", "1440", "--height=900",
	})
	if width != "1440" || height != "900" {
		t.Fatalf("应取最后出现的宽高，实际 width=%q height=%q", width, height)
	}
}
